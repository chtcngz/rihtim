package explorer

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/chtcngz/rihtim/internal/docker"
)

// kafkaLab is a Kafka that asks for a login, with clients that keep one each ("user:password").
type kafkaLab struct {
	m    *Manager
	eng  *fakeEngine
	done chan SessionInfo
	// right is the login let in; refusal is what the agent answers for another.
	right, refusal string
}

func newKafkaLab(t *testing.T, own string, clients ...string) *kafkaLab {
	jaas := func(login string) string {
		var user, password string
		fmt.Sscanf(login, "%1s:%s", &user, &password)
		return fmt.Sprintf(`org.apache.kafka.common.security.plain.PlainLoginModule required username=%q password=%q;`, user, password)
	}
	l := &kafkaLab{done: make(chan SessionInfo, 8), refusal: "SASL_AUTHENTICATION_FAILED: SASL Authentication failed."}
	l.m, l.eng = newTestManager(t)
	env := map[string]string{"KAFKA_ADVERTISED_LISTENERS": "CLIENT://kafka:9092",
		"KAFKA_LISTENER_SECURITY_PROTOCOL_MAP": "CLIENT:SASL_PLAINTEXT", "KAFKA_SASL_ENABLED_MECHANISMS": "PLAIN"}
	if own != "" {
		env["KAFKA_LISTENER_NAME_CLIENT_PLAIN_SASL_JAAS_CONFIG"] = jaas(own)
	}
	_, l.eng.target = sibling("k", "kafka", "apache/kafka:3.9.1", env)
	l.eng.others = map[string]docker.ContainerDetails{}
	for i, login := range clients {
		c, d := sibling(fmt.Sprint("c", i), fmt.Sprint("client", i), "app", map[string]string{"BROKERS": "kafka:9092", "J": jaas(login)})
		c.State = "running"
		l.eng.listed = append(l.eng.listed, c)
		l.eng.others[c.ID] = d
	}
	l.m.agent = agentFS(t, "manifest.json", agentTag("b"))
	tool := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tried := l.tried()
		if r.URL.Path == "/cluster" && tried[len(tried)-1] != l.right {
			http.Error(w, l.refusal, http.StatusBadGateway)
		}
	}))
	t.Cleanup(tool.Close)
	l.eng.tool = tool
	l.m.OnStatus = func(s SessionInfo) {
		if s.Phase == PhaseReady || s.Phase == PhaseError || s.Phase == PhaseLogin {
			l.done <- s
		}
	}
	return l
}

func (l *kafkaLab) tried() []string {
	l.eng.mu.Lock()
	defer l.eng.mu.Unlock()
	var out []string
	for _, s := range l.eng.specs {
		e := envOf2(s)
		out = append(out, e["KAFKA_SASL_USERNAME"]+":"+e["KAFKA_SASL_PASSWORD"])
	}
	return out
}

func (l *kafkaLab) open(t *testing.T, login *Login) SessionInfo {
	t.Helper()
	if _, err := l.m.OpenKafka(context.Background(), "k", login); err != nil {
		t.Fatal(err)
	}
	select {
	case s := <-l.done:
		return s
	case <-time.After(20 * time.Second):
		t.Fatal("timeout")
	}
	return SessionInfo{}
}

func (l *kafkaLab) want(t *testing.T, s SessionInfo, phase string, tried ...string) {
	t.Helper()
	if got := l.tried(); s.Phase != phase || !slices.Equal(got, tried) {
		t.Errorf("%s (%s %s), tried %q; want %s, %q", s.Phase, s.Text, s.Error, got, phase, tried)
	}
	running := 0
	if phase == PhaseReady {
		running = 1
	}
	if len(l.eng.running) != running {
		t.Errorf("containers left: %v", l.eng.running)
	}
}

// A Kafka whose settings hold no login is opened with the one its clients use.
func TestKafkaOpensWithItsClientsLogin(t *testing.T) {
	l := newKafkaLab(t, "", "a:old", "b:right")
	l.right = "b:right"
	l.want(t, l.open(t, &Login{Manage: true}), PhaseReady, "a:old", "b:right")
	names := map[string]bool{}
	for _, s := range l.eng.specs {
		// The engine may still be removing the last try's container, and its name is taken till then.
		if names[s.Name] {
			t.Errorf("two containers named %s", s.Name)
		}
		names[s.Name] = true
		if envOf2(s)["RIHTIM_MANAGE"] != "1" {
			t.Error("the settings chosen were lost")
		}
	}
}

// Where none works the developer is asked, after three tries at most, two of one user, and opening it
// again tries only what is not refused already.
func TestKafkaStopsAfterAFewLogins(t *testing.T) {
	l := newKafkaLab(t, "a:own", "a:1", "a:2", "b:1", "c:1")
	s := l.open(t, nil)
	l.want(t, s, PhaseLogin, "a:own", "a:1", "b:1")
	if s.Text != "Kafka refused the login." {
		t.Errorf("text %q", s.Text)
	}
	l.want(t, l.open(t, nil), PhaseLogin, "a:own", "a:1", "b:1", "a:own")
}

func TestKafkaSaysWhatItAsksFor(t *testing.T) {
	l := newKafkaLab(t, "", "a:1")
	s := l.open(t, nil)
	l.want(t, s, PhaseLogin, "a:1")
	if !slices.Equal(s.Mechanisms, []string{"PLAIN"}) || s.Text != "The broker asks for a SASL login (PLAIN) and its settings hold none." {
		t.Errorf("%+v", s)
	}
}

// A login the developer typed is the only one tried.
func TestKafkaTypedLoginIsTheOnlyOne(t *testing.T) {
	l := newKafkaLab(t, "", "a:1")
	l.right = "a:1"
	l.want(t, l.open(t, &Login{Username: "me", Password: "mine"}), PhaseLogin, "me:mine")
}

// A mechanism the broker does not take is a definite answer: it is not waited for as a broker starting.
func TestKafkaMechanismRefused(t *testing.T) {
	l := newKafkaLab(t, "")
	l.refusal = "UNSUPPORTED_SASL_MECHANISM: The broker does not support the requested SASL mechanism."
	start := time.Now()
	s := l.open(t, &Login{Username: "me", Password: "mine"})
	if s.Phase != PhaseLogin || time.Since(start) > brokerWait/2 {
		t.Errorf("%+v after %s", s, time.Since(start))
	}
}
