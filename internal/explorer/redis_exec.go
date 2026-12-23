package explorer

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/chtcngz/rihtim/internal/docker"
)

// Send keys and values only over stdin, never in the Docker exec command
// (visible in Engine events). head terminates stdin even on Windows named
// pipes without CloseWrite. Both scripts check the length before using it.
func redisExec(ctx context.Context, cl *docker.Client, t Target, cmd []string, payload string, consume func(io.Reader) error) error {
	if !containerIDPattern.MatchString(t.ID) || !t.Running || !redisImages[imageBase(t.Image)] || t.NetworkMode == "host" || strings.HasPrefix(t.NetworkMode, "container:") {
		return errors.New("Unsupported Redis container.")
	}
	password := redisPassword(t)
	if t.Auth != nil && t.Auth.User != "" && len(cmd) > 0 {
		cmd = append([]string{cmd[0], "--user", t.Auth.User}, cmd[1:]...)
	}
	n := strconv.Itoa(len(payload))
	args := []string{"/bin/sh", "-c", `head -c "$0" | exec "$@"`, n}
	subscribe := len(cmd) > 0 && cmd[len(cmd)-1] == "SUBSCRIBE"
	if subscribe {
		// Keep stdin for cancellation. A bounded watchdog also covers a
		// broken transport where the daemon never forwards EOF.
		args = []string{"/bin/sh", "-c", `IFS= read -r channel || exit 1
printf %s "$channel" | timeout 300 "$@" &
pid=$!
IFS= read -r stop
kill "$pid" 2>/dev/null
wait "$pid"`, "redis-sub"}
		payload += "\n"
	}
	args = append(args, cmd...)
	if !subscribe {
		args = append(args, n)
	}
	create := map[string]any{"AttachStdin": true, "AttachStdout": true, "AttachStderr": true, "Cmd": args}
	if password != "" {
		create["Env"] = []string{"REDISCLI_AUTH=" + password}
	}
	var ex struct{ ID string }
	if err := cl.DoJSON(ctx, http.MethodPost, "/containers/"+t.ID+"/exec", create, &ex); err != nil || !containerIDPattern.MatchString(ex.ID) {
		return errRedisRead
	}
	conn, err := cl.Dial(ctx)
	if err != nil {
		return errRedisRead
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() {
		if subscribe {
			conn.SetWriteDeadline(time.Now().Add(200 * time.Millisecond))
			io.WriteString(conn, "\n")
		}
		conn.Close()
	})
	defer stop()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://docker/exec/"+ex.ID+"/start", strings.NewReader(`{"Detach":false,"Tty":false}`))
	if err != nil {
		return errRedisRead
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Upgrade", "tcp")
	if req.Write(conn) != nil {
		return errRedisRead
	}
	r := bufio.NewReader(conn)
	resp, err := http.ReadResponse(r, req)
	if err != nil || resp.StatusCode != http.StatusSwitchingProtocols {
		return errRedisRead
	}
	if len(payload) > 0 {
		if _, err := io.WriteString(conn, payload); err != nil {
			return errRedisRead
		}
	}
	return consume(r)
}
