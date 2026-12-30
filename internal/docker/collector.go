package docker

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/chtcngz/rihtim/internal/run"
)

const (
	defaultCollectInterval = 2500 * time.Millisecond
	maxHistorySamples      = 60
	// inspectCacheTTL: an inspect is read again when the container's state or health changes, when an
	// event says it started, stopped or changed, and otherwise after this long (for restart counts).
	inspectCacheTTL = 30 * time.Second
	// inspectCacheTTLIdle: while idle, passes come every idleInterval; inspects stay this long.
	inspectCacheTTLIdle = 2 * time.Minute
	dfCacheTTL          = 25 * time.Second
	// dfTimeout: measuring a large disk takes the engine minutes; it goes on beside the passes.
	dfTimeout      = 3 * time.Minute
	maxStatWorkers = 8
	// sizeCacheTTL: size=1 makes the engine walk every container's writable layer, so it is asked
	// for now and then, not on every pass.
	sizeCacheTTL = 30 * time.Second
	// idleInterval: with no window to show them, passes only keep the container list (tray, domains)
	// current; no per-container stats and no sizes.
	idleInterval = 15 * time.Second
	// eventGap, eventGapIdle: a container event (start, die, health...) collects at once, but not more
	// often than this, so that a crash-looping container does not keep the collector busy.
	eventGap     = 1 * time.Second
	eventGapIdle = 5 * time.Second
)

// Of a pass's time, what it gives to the slow reads: the rest is for the containers and their CPU and
// memory. Variables for the tests.
var (
	dfWait   = 2 * time.Second
	sizeWait = 8 * time.Second
)

// ContainerAlert highlights an unhealthy, crash-looping, or OOM-killed container.
type ContainerAlert struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Project      string `json:"project,omitempty"`
	Service      string `json:"service,omitempty"`
	Reason       string `json:"reason"` // unhealthy | crashloop | failed | oom
	Status       string `json:"status"`
	RestartCount int    `json:"restartCount,omitempty"`
	ExitCode     int    `json:"exitCode,omitempty"`
}

// ContainerHealthSummary groups abnormal container states for the Overview banner and summary tile.
type ContainerHealthSummary struct {
	Unhealthy []ContainerAlert `json:"unhealthy"`
	CrashLoop []ContainerAlert `json:"crashLoop"`
	// Exited with an error after restarts, and Docker starts it no more (on-failure:N gave up, or
	// the developer stopped it while it crashed): down, not looping.
	Failed      []ContainerAlert `json:"failed"`
	OOMKilled   []ContainerAlert `json:"oomKilled"`
	TotalAlerts int              `json:"totalAlerts"`
}

// DiskConsumer represents a top container + log disk consumer.
type DiskConsumer struct {
	Kind         string `json:"kind"` // container
	ID           string `json:"id"`
	Name         string `json:"name"`
	Project      string `json:"project,omitempty"`
	Size         int64  `json:"size"`
	WritableSize int64  `json:"writableSize"`
	LogSize      int64  `json:"logSize"`
	RootFsSize   int64  `json:"rootFsSize,omitempty"`
}

// SecurityFinding represents one container security audit issue.
type SecurityFinding struct {
	Severity      string `json:"severity"` // high | warn | info
	Category      string `json:"category"` // root | privileged | public-port
	ContainerID   string `json:"containerId"`
	ContainerName string `json:"containerName"`
	Project       string `json:"project,omitempty"`
	Detail        string `json:"detail"`
	Port          int    `json:"port,omitempty"`
}

// LogRotationStatus reports whether Docker daemon/container log rotation is configured.
type LogRotationStatus struct {
	Configured          bool   `json:"configured"`
	Driver              string `json:"driver"`
	MaxSize             string `json:"maxSize,omitempty"`
	MaxFile             string `json:"maxFile,omitempty"`
	UnboundedContainers int    `json:"unboundedContainers"`
	Warning             string `json:"warning,omitempty"`
	RecommendedSnippet  string `json:"recommendedSnippet,omitempty"`
}

// Snapshot is a single aggregated engine state pushed to the UI and SSE/WebSocket clients.
type Snapshot struct {
	Timestamp   time.Time              `json:"timestamp"`
	ContextID   string                 `json:"contextId"`
	ContextName string                 `json:"contextName"`
	ContextEnv  string                 `json:"contextEnv"`
	HostAddress string                 `json:"hostAddress"`
	Local       bool                   `json:"local"`             // the engine is this computer's, its WSL included
	Brought     []int                  `json:"brought,omitempty"` // a server's ports that answer on localhost here
	Info        *Info                  `json:"info,omitempty"`
	Containers  []Container            `json:"containers"`
	Stats       []Stat                 `json:"stats"`
	StatsPaused bool                   `json:"statsPaused,omitempty"` // idle: Stats left empty on purpose
	DiskUsage   []Usage                `json:"diskUsage,omitempty"`
	HistoryCPU  []float64              `json:"historyCpu"`
	HistoryMem  []int64                `json:"historyMem"`
	Health      ContainerHealthSummary `json:"health"`
	TopDisk     []DiskConsumer         `json:"topDisk"`
	Security    []SecurityFinding      `json:"security"`
	LogRotation *LogRotationStatus     `json:"logRotation,omitempty"`
	Error       string                 `json:"error,omitempty"`
	// The running containers' local domains (DomainTable); DomainsDirect: a port that is not
	// published gets one too.
	Domains       []Domain `json:"domains"`
	DomainsDirect bool     `json:"domainsDirect"`
}

type cachedInspect struct {
	summary ContainerInspectSummary
	state   string
	status  string
	at      time.Time
}

// EnrichFunc computes security findings and log rotation status from a collection cycle.
type EnrichFunc func(ctx context.Context, cl *Client, inspects []ContainerInspectSummary, info *Info) ([]SecurityFinding, *LogRotationStatus)

// StatsCollector polls the active Docker Engine on a steady cadence and caches + broadcasts snapshots.
type StatsCollector struct {
	mgr      *ContextManager
	interval time.Duration

	mu           sync.RWMutex
	latest       Snapshot
	historyCPU   []float64
	historyMem   []int64
	inspectCache map[string]cachedInspect
	dfUsage      []Usage
	dfAt         time.Time
	dfCancel     context.CancelFunc // of the read under way, nil: none
	dfRead       int                // counts the reads, so that one given up does not end the next one's
	// Log sizes read by the helper container (Docker Desktop), by log path, for logSizesCtx.
	logSizes     map[string]int64
	logSizesCtx  string
	logSizesNext time.Time
	logSizesBusy bool
	subs         map[chan Snapshot]struct{}
	enrichFn     EnrichFunc
	sizes        map[string][2]int64 // container id -> SizeRw, SizeRootFs
	sizesAt      time.Time
	lastPass     time.Time
	// The last CPU sample of each running container, for CPU% from one-shot stats reads.
	cpuPrev map[string]CPUSample
	// The last stats read and when: a pass that an event brings sooner than the interval reuses them
	// (the containers' states are what it is for), so a busy engine is not read faster than the cadence.
	lastStats []Stat
	statsAt   time.Time

	idle atomic.Bool

	triggerCh chan struct{}
	eventCh   chan struct{}
	// evCancel ends the event stream of the current context (ResetForContext opens the next one).
	evCancel context.CancelFunc
	stopOnce sync.Once
	stopCh   chan struct{}
}

// NewStatsCollector creates a StatsCollector bound to mgr.
func NewStatsCollector(mgr *ContextManager, interval time.Duration) *StatsCollector {
	if interval <= 0 {
		interval = defaultCollectInterval
	}
	return &StatsCollector{
		mgr:          mgr,
		interval:     interval,
		inspectCache: map[string]cachedInspect{},
		subs:         map[chan Snapshot]struct{}{},
		triggerCh:    make(chan struct{}, 1),
		eventCh:      make(chan struct{}, 1),
		stopCh:       make(chan struct{}),
	}
}

// SetEnricher sets an optional hook to compute security findings and log rotation status.
func (sc *StatsCollector) SetEnricher(fn EnrichFunc) {
	sc.mu.Lock()
	sc.enrichFn = fn
	sc.mu.Unlock()
}

// Start runs the collection loop until ctx is cancelled or Stop is called.
func (sc *StatsCollector) Start(ctx context.Context) {
	ctx = run.Look(ctx)
	go sc.watchEvents(ctx)
	sc.collectOnce(ctx)
	ticker := time.NewTicker(sc.interval)
	defer ticker.Stop()
	var deferred <-chan time.Time // an event that came too soon after the last pass
	for {
		select {
		case <-ctx.Done():
			return
		case <-sc.stopCh:
			return
		case <-ticker.C:
			if sc.idle.Load() && time.Since(sc.lastPassAt()) < idleInterval {
				continue
			}
			sc.collectOnce(ctx)
		case <-sc.triggerCh:
			sc.collectOnce(ctx)
		case <-sc.eventCh:
			gap := eventGap
			if sc.idle.Load() {
				gap = eventGapIdle
			}
			if wait := gap - time.Since(sc.lastPassAt()); wait > 0 {
				if deferred == nil {
					deferred = time.After(wait)
				}
				continue
			}
			sc.collectOnce(ctx)
		case <-deferred:
			deferred = nil
			sc.collectOnce(ctx)
		}
	}
}

func (sc *StatsCollector) lastPassAt() time.Time {
	sc.mu.RLock()
	defer sc.mu.RUnlock()
	return sc.lastPass
}

// containerEvents are the events that change what a snapshot shows of a container.
var containerEvents = []string{"create", "start", "restart", "die", "stop", "kill", "destroy", "pause", "unpause", "rename", "health_status", "oom"}

// watchEvents follows the active engine's container events: each one drops that container's cached
// inspect and asks for a pass (see eventGap), so a start, stop or crash shows at once rather than at the
// next tick. When the stream ends (engine restart, context switch) it is opened again.
func (sc *StatsCollector) watchEvents(ctx context.Context) {
	backoff := time.Second
	for {
		evCtx, cancel := context.WithCancel(ctx)
		sc.mu.Lock()
		sc.evCancel = cancel
		sc.mu.Unlock()
		opened, err := sc.streamEvents(evCtx)
		cancel()
		if opened || run.Asleep(err) { // it may be opened any moment
			backoff = time.Second
		}
		select {
		case <-ctx.Done():
			return
		case <-sc.stopCh:
			return
		case <-time.After(backoff):
		}
		if !opened && !run.Asleep(err) && backoff < 30*time.Second {
			backoff *= 2
		}
	}
}

// streamEvents reads one event stream until it ends; opened reports whether the engine answered.
func (sc *StatsCollector) streamEvents(ctx context.Context) (opened bool, err error) {
	cl := sc.mgr.ActiveClient()
	if cl == nil {
		return false, nil
	}
	rc, err := cl.EventsStream(ctx, map[string][]string{"type": {"container"}, "event": containerEvents})
	if err != nil {
		return false, err
	}
	defer rc.Close()
	go func() {
		select {
		case <-ctx.Done():
		case <-sc.stopCh:
		}
		rc.Close()
	}()
	scan := bufio.NewScanner(rc)
	scan.Buffer(make([]byte, 64<<10), 1<<20)
	for scan.Scan() {
		var ev struct {
			Actor struct {
				ID string `json:"ID"`
			} `json:"Actor"`
		}
		if json.Unmarshal(scan.Bytes(), &ev) != nil {
			continue
		}
		if ev.Actor.ID != "" {
			sc.mu.Lock()
			delete(sc.inspectCache, ev.Actor.ID)
			sc.mu.Unlock()
		}
		select {
		case sc.eventCh <- struct{}{}:
		default:
		}
	}
	return true, nil
}

// SetIdle pauses the expensive part of collection (per-container stats, sizes) while nothing shows
// it, e.g. the window is hidden in the tray, and slows the cadence to idleInterval. Leaving idle
// collects at once.
func (sc *StatsCollector) SetIdle(idle bool) {
	if sc.idle.Swap(idle) && !idle {
		sc.TriggerNow()
	}
}

// Idle reports whether the collector is paused by SetIdle.
func (sc *StatsCollector) Idle() bool { return sc.idle.Load() }

// Stop stops the collector loop.
func (sc *StatsCollector) Stop() {
	sc.stopOnce.Do(func() {
		close(sc.stopCh)
	})
}

// TriggerNow schedules an immediate collection pass.
func (sc *StatsCollector) TriggerNow() {
	select {
	case sc.triggerCh <- struct{}{}:
	default:
	}
}

// InvalidateDiskCache clears cached disk usage so the next tick refreshes it.
func (sc *StatsCollector) InvalidateDiskCache() {
	sc.mu.Lock()
	sc.dfAt = time.Time{}
	sc.dropDiskRead() // it may have begun before what changed
	sc.mu.Unlock()
	sc.TriggerNow()
}

// ResetForContext clears cached history and inspect entries after a context switch and triggers a refresh.
func (sc *StatsCollector) ResetForContext() {
	sc.mu.Lock()
	sc.historyCPU = nil
	sc.historyMem = nil
	sc.inspectCache = map[string]cachedInspect{}
	sc.dfUsage = nil
	sc.dfAt = time.Time{}
	sc.dropDiskRead()
	sc.logSizes = nil
	sc.logSizesCtx = ""
	sc.logSizesNext = time.Time{}
	sc.sizes = nil
	sc.sizesAt = time.Time{}
	sc.cpuPrev = nil
	sc.lastStats, sc.statsAt = nil, time.Time{}
	if sc.evCancel != nil {
		sc.evCancel() // the stream of the context left; watchEvents opens the new one's
	}
	act := sc.mgr.Active()
	cl := sc.mgr.ActiveClient()
	hostAddr, local := engineAt(cl)
	sc.latest = Snapshot{
		Timestamp:   time.Now(),
		ContextID:   act.ID,
		ContextName: act.Name,
		ContextEnv:  act.Environment,
		HostAddress: hostAddr,
		Local:       local,
		Containers:  []Container{},
		Stats:       []Stat{},
		HistoryCPU:  []float64{},
		HistoryMem:  []int64{},
		TopDisk:     []DiskConsumer{},
		Security:    []SecurityFinding{},
		Domains:     []Domain{},
	}
	sc.mu.Unlock()
	sc.TriggerNow()
}

// Latest returns the most recently collected Snapshot.
func (sc *StatsCollector) Latest() Snapshot {
	sc.mu.RLock()
	defer sc.mu.RUnlock()
	return sc.latest
}

// PublishedPorts returns the ports a container publishes when it runs, as its last inspect read them
// (cached, of any age): a stopped container's list shows none, its host config still has them.
func (sc *StatsCollector) PublishedPorts(id string) []Port {
	sc.mu.RLock()
	defer sc.mu.RUnlock()
	if c, ok := sc.inspectCache[id]; ok {
		return c.summary.Ports
	}
	return nil
}

// Subscribe returns a buffered channel receiving snapshots and an unsubscribe function.
func (sc *StatsCollector) Subscribe() (<-chan Snapshot, func()) {
	ch := make(chan Snapshot, 4)
	sc.mu.Lock()
	sc.subs[ch] = struct{}{}
	latest := sc.latest
	sc.mu.Unlock()
	if !latest.Timestamp.IsZero() {
		select {
		case ch <- latest:
		default:
		}
	}
	return ch, func() {
		sc.mu.Lock()
		if _, ok := sc.subs[ch]; ok {
			delete(sc.subs, ch)
			close(ch)
		}
		sc.mu.Unlock()
	}
}

func (sc *StatsCollector) broadcast(snap Snapshot) {
	sc.mu.RLock()
	subs := make([]chan Snapshot, 0, len(sc.subs))
	for ch := range sc.subs {
		subs = append(subs, ch)
	}
	sc.mu.RUnlock()

	for _, ch := range subs {
		select {
		case ch <- snap:
		default:
			// Drop oldest unread snapshot so slow subscribers never block the collector.
			select {
			case <-ch:
			default:
			}
			select {
			case ch <- snap:
			default:
			}
		}
	}
}

func (sc *StatsCollector) collectOnce(parent context.Context) {
	ctx, cancel := context.WithTimeout(parent, 15*time.Second)
	defer cancel()
	idle := sc.idle.Load()
	sc.mu.Lock()
	sc.lastPass = time.Now()
	sc.mu.Unlock()

	act := sc.mgr.Active()
	cl := sc.mgr.ActiveClient()
	hostAddr, local := engineAt(cl)

	snap := Snapshot{
		Timestamp:   time.Now(),
		ContextID:   act.ID,
		ContextName: act.Name,
		ContextEnv:  act.Environment,
		HostAddress: hostAddr,
		Local:       local,
		Containers:  []Container{},
		Stats:       []Stat{},
		HistoryCPU:  []float64{},
		HistoryMem:  []int64{},
		Health: ContainerHealthSummary{
			Unhealthy: []ContainerAlert{},
			CrashLoop: []ContainerAlert{},
			Failed:    []ContainerAlert{},
			OOMKilled: []ContainerAlert{},
		},
		TopDisk:  []DiskConsumer{},
		Security: []SecurityFinding{},
		Domains:  []Domain{},
	}

	if cl == nil {
		snap.Error = "no active docker client"
		sc.commitSnapshot(snap)
		return
	}

	snap.Brought = cl.Brought()

	info, infoErr := cl.InfoAPI(ctx)
	if infoErr == nil {
		snap.Info = &info
	}

	sc.mu.RLock()
	sizesFresh := !sc.sizesAt.IsZero() && time.Since(sc.sizesAt) < sizeCacheTTL
	sc.mu.RUnlock()
	withSize := !idle && !sizesFresh
	containers, withSize, err := sc.listContainers(ctx, cl, withSize)
	if err != nil {
		if infoErr != nil {
			snap.Error = infoErr.Error()
		} else {
			snap.Error = err.Error()
		}
		sc.commitSnapshot(snap)
		return
	}
	sortContainers(containers)
	sc.applySizes(containers, withSize)

	snap.DiskUsage = sc.diskUsage(parent, cl)

	// Inspect containers (cached for inspectCacheTTL when State/Status unchanged).
	inspects := sc.collectInspects(ctx, cl, containers)
	inspectByID := make(map[string]ContainerInspectSummary, len(inspects))
	for _, ins := range inspects {
		inspectByID[ins.ID] = ins
	}

	// Collect stats concurrently across running containers; not while idle.
	var stats []Stat
	statsRead := false
	if idle {
		stats = []Stat{}
		snap.StatsPaused = true
	} else {
		stats, statsRead = sc.statsFor(ctx, cl, containers)
	}
	snap.Stats = stats

	// Enrich container structs, compute health alerts and top disk consumers.
	var topDisk []DiskConsumer
	isLocalHost := act.Type == ContextLocal || act.Type == ContextUnix || act.Type == ContextNpipe
	var logSizes map[string]int64
	if desktop := isDesktopEngine(snap.Info); isLocalHost || desktop {
		logSizes = sc.logSizesFor(cl, act.ID, inspects, !desktop, idle)
	}
	for i := range containers {
		c := &containers[i]
		failed := false
		if ins, ok := inspectByID[c.ID]; ok {
			c.RestartCount = ins.RestartCount
			c.OOMKilled = ins.OOMKilled
			c.ExitCode = ins.ExitCode
			c.Serves = ins.Serves
			if ins.Health != "" {
				c.Health = ins.Health
			}
			c.CrashLoop = isCrashLoop(c.State, ins)
			failed = gaveUp(c.State, ins)
			if size, ok := logSizes[ins.LogPath]; ok && ins.LogPath != "" {
				c.LogSize = size
			}
		} else {
			c.CrashLoop = c.State == "restarting"
		}

		if strings.EqualFold(c.State, "running") && c.Health == "unhealthy" {
			snap.Health.Unhealthy = append(snap.Health.Unhealthy, ContainerAlert{
				ID: c.ID, Name: c.Name, Project: c.Project, Service: c.Service,
				Reason: "unhealthy", Status: c.Status, RestartCount: c.RestartCount, ExitCode: c.ExitCode,
			})
		}
		if c.OOMKilled {
			snap.Health.OOMKilled = append(snap.Health.OOMKilled, ContainerAlert{
				ID: c.ID, Name: c.Name, Project: c.Project, Service: c.Service,
				Reason: "oom", Status: c.Status, RestartCount: c.RestartCount, ExitCode: c.ExitCode,
			})
		}
		if c.CrashLoop {
			snap.Health.CrashLoop = append(snap.Health.CrashLoop, ContainerAlert{
				ID: c.ID, Name: c.Name, Project: c.Project, Service: c.Service,
				Reason: "crashloop", Status: c.Status, RestartCount: c.RestartCount, ExitCode: c.ExitCode,
			})
		}
		if failed {
			snap.Health.Failed = append(snap.Health.Failed, ContainerAlert{
				ID: c.ID, Name: c.Name, Project: c.Project, Service: c.Service,
				Reason: "failed", Status: c.Status, RestartCount: c.RestartCount, ExitCode: c.ExitCode,
			})
		}

		bloat := c.SizeRw + c.LogSize
		if bloat > 0 || c.SizeRootFs > 0 {
			topDisk = append(topDisk, DiskConsumer{
				Kind:         "container",
				ID:           c.ID,
				Name:         c.Name,
				Project:      c.Project,
				Size:         bloat,
				WritableSize: c.SizeRw,
				LogSize:      c.LogSize,
				RootFsSize:   c.SizeRootFs,
			})
		}
	}
	snap.Health.TotalAlerts = len(snap.Health.Unhealthy) + len(snap.Health.CrashLoop) + len(snap.Health.Failed) + len(snap.Health.OOMKilled)
	snap.Containers = containers
	snap.DomainsDirect = reachesContainers(isLocalHost, hostAddr, snap.Info)
	snap.Domains = DomainTable(containers, hostAddr, snap.Local, snap.DomainsDirect)

	sort.SliceStable(topDisk, func(i, j int) bool {
		if topDisk[i].Size != topDisk[j].Size {
			return topDisk[i].Size > topDisk[j].Size
		}
		return topDisk[i].RootFsSize > topDisk[j].RootFsSize
	})
	if len(topDisk) > 3 {
		topDisk = topDisk[:3]
	}
	snap.TopDisk = topDisk

	// Update CPU / Memory ring buffer.
	cpus := 1
	if snap.Info != nil && snap.Info.CPUs > 0 {
		cpus = snap.Info.CPUs
	}
	var sumCPU float64
	var sumMem int64
	for _, s := range stats {
		sumCPU += s.CPU
		sumMem += s.Memory
	}
	sc.mu.Lock()
	// One sample per stats read: passes an event brought forward do not crowd the history.
	if statsRead {
		sc.historyCPU = appendSampleFloat(sc.historyCPU, sumCPU/float64(cpus), maxHistorySamples)
		sc.historyMem = appendSampleInt64(sc.historyMem, sumMem, maxHistorySamples)
	}
	snap.HistoryCPU = append([]float64{}, sc.historyCPU...)
	snap.HistoryMem = append([]int64{}, sc.historyMem...)
	enrichFn := sc.enrichFn
	sc.mu.Unlock()

	if enrichFn != nil {
		sec, rot := enrichFn(ctx, cl, inspects, snap.Info)
		if sec != nil {
			snap.Security = sec
		}
		snap.LogRotation = rot
	}

	sc.commitSnapshot(snap)
}

// logSizesFor returns the sizes of the containers' log files, by path. They are read from this
// computer when it has them (tryLocal: Linux, beside the engine). Otherwise (Docker Desktop keeps
// them in its VM, or they are root's only) a helper container on the engine reads them, in the
// background every logSizeTTL; until it answers the last sizes it read are used.
func (sc *StatsCollector) logSizesFor(cl *Client, ctxID string, inspects []ContainerInspectSummary, tryLocal, idle bool) map[string]int64 {
	var paths []string
	for _, ins := range inspects {
		if ins.LogPath != "" {
			paths = append(paths, ins.LogPath)
		}
	}
	sizes := make(map[string]int64, len(paths))
	if len(paths) == 0 {
		return sizes
	}
	if tryLocal {
		missed := false
		for _, p := range paths {
			if fi, err := os.Stat(p); err == nil {
				sizes[p] = fi.Size()
			} else {
				missed = true
			}
		}
		if !missed {
			return sizes
		}
	}

	sc.mu.Lock()
	if sc.logSizesCtx == ctxID {
		for p, n := range sc.logSizes {
			if _, ok := sizes[p]; !ok {
				sizes[p] = n
			}
		}
	}
	// Not while idle (no window shows them): the last sizes stand.
	start := !idle && !sc.logSizesBusy && (sc.logSizesCtx != ctxID || !time.Now().Before(sc.logSizesNext))
	if start {
		sc.logSizesBusy = true
	}
	sc.mu.Unlock()
	if !start {
		return sizes
	}

	go func() {
		ctx, cancel := context.WithTimeout(run.Look(context.Background()), logHelperBudget)
		defer cancel()
		got, err := cl.LogSizesViaHelper(ctx, paths)
		sc.mu.Lock()
		sc.logSizesBusy = false
		if err != nil {
			// The image cannot be pulled, or the engine refuses the helper: try again later.
			sc.logSizesNext = time.Now().Add(2 * time.Minute)
			if sc.logSizesCtx != ctxID {
				sc.logSizes, sc.logSizesCtx = nil, ctxID
			}
			sc.mu.Unlock()
			return
		}
		sc.logSizes, sc.logSizesCtx = got, ctxID
		sc.logSizesNext = time.Now().Add(logSizeTTL)
		sc.mu.Unlock()
		sc.TriggerNow()
	}()
	return sizes
}

// listContainers lists the containers, with their sizes where asked. An engine that takes too long over
// the sizes is asked without them, and for the sizes again after sizeCacheTTL. sized: they are in it.
func (sc *StatsCollector) listContainers(ctx context.Context, cl *Client, withSize bool) (list []Container, sized bool, err error) {
	if !withSize {
		list, err = cl.ContainersAPI(ctx, false)
		return list, false, err
	}
	sizeCtx, cancel := context.WithTimeout(ctx, sizeWait)
	defer cancel()
	list, err = cl.ContainersAPI(sizeCtx, true)
	if err == nil || sizeCtx.Err() == nil || ctx.Err() != nil {
		return list, true, err
	}
	sc.mu.Lock()
	sc.sizesAt = time.Now()
	sc.mu.Unlock()
	list, err = cl.ContainersAPI(ctx, false)
	return list, false, err
}

// diskUsage gives the disk usage last read. One that is old is read again beside the pass, which waits
// for it only dfWait: a large disk takes longer than a whole pass has, and the CPU and memory of the
// containers come after it.
func (sc *StatsCollector) diskUsage(parent context.Context, cl *Client) []Usage {
	sc.mu.Lock()
	if sc.dfCancel != nil || (!sc.dfAt.IsZero() && time.Since(sc.dfAt) < dfCacheTTL) {
		defer sc.mu.Unlock()
		return sc.dfUsage
	}
	ctx, cancel := context.WithTimeout(parent, dfTimeout)
	sc.dfRead++
	read := sc.dfRead
	sc.dfCancel = cancel
	sc.mu.Unlock()

	done := make(chan struct{})
	go func() {
		defer close(done)
		defer cancel()
		usage, _, err := cl.DiskUsageAPI(ctx)
		sc.mu.Lock()
		defer sc.mu.Unlock()
		if read != sc.dfRead {
			return // dropped meanwhile
		}
		sc.dfCancel, sc.dfAt = nil, time.Now()
		if err == nil {
			sc.dfUsage = usage
		}
	}()
	select {
	case <-done:
	case <-time.After(dfWait):
	}
	sc.mu.RLock()
	defer sc.mu.RUnlock()
	return sc.dfUsage
}

// dropDiskRead gives up the disk usage read under way. sc.mu is held.
func (sc *StatsCollector) dropDiskRead() {
	if sc.dfCancel != nil {
		sc.dfCancel()
		sc.dfCancel = nil
		sc.dfRead++
	}
}

// applySizes keeps the containers' sizes: fresh ones (withSize) are remembered, otherwise the
// remembered ones are filled in.
func (sc *StatsCollector) applySizes(containers []Container, withSize bool) {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	if withSize {
		sc.sizes = make(map[string][2]int64, len(containers))
		for _, c := range containers {
			sc.sizes[c.ID] = [2]int64{c.SizeRw, c.SizeRootFs}
		}
		sc.sizesAt = time.Now()
		return
	}
	for i := range containers {
		if sz, ok := sc.sizes[containers[i].ID]; ok {
			containers[i].SizeRw, containers[i].SizeRootFs = sz[0], sz[1]
		}
	}
}

func (sc *StatsCollector) commitSnapshot(snap Snapshot) {
	sc.mu.Lock()
	sc.latest = snap
	sc.mu.Unlock()
	sc.broadcast(snap)
}

func (sc *StatsCollector) collectInspects(ctx context.Context, cl *Client, containers []Container) []ContainerInspectSummary {
	now := time.Now()
	var need []Container
	out := make([]ContainerInspectSummary, 0, len(containers))

	ttl := inspectCacheTTL
	if sc.idle.Load() {
		ttl = inspectCacheTTLIdle
	}
	sc.mu.RLock()
	for _, c := range containers {
		if cached, ok := sc.inspectCache[c.ID]; ok &&
			cached.state == c.State &&
			cached.status == statusKey(c.Status) &&
			now.Sub(cached.at) < ttl {
			out = append(out, cached.summary)
		} else {
			need = append(need, c)
		}
	}
	sc.mu.RUnlock()

	if len(need) == 0 {
		return out
	}

	type res struct {
		c   Container
		ins ContainerInspectSummary
		ok  bool
	}
	jobs := make(chan Container, len(need))
	results := make(chan res, len(need))
	workers := min(maxStatWorkers, len(need))
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for c := range jobs {
				ins, err := cl.ContainerInspectAPI(ctx, c.ID)
				results <- res{c: c, ins: ins, ok: err == nil}
			}
		}()
	}
	for _, c := range need {
		jobs <- c
	}
	close(jobs)
	wg.Wait()
	close(results)

	sc.mu.Lock()
	for r := range results {
		if r.ok {
			sc.inspectCache[r.c.ID] = cachedInspect{
				summary: r.ins,
				state:   r.c.State,
				status:  statusKey(r.c.Status),
				at:      now,
			}
			out = append(out, r.ins)
		}
	}
	// Prune removed containers from cache.
	live := make(map[string]bool, len(containers))
	for _, c := range containers {
		live[c.ID] = true
	}
	for id := range sc.inspectCache {
		if !live[id] {
			delete(sc.inspectCache, id)
		}
	}
	sc.mu.Unlock()
	return out
}

// statsFor reads the running containers' stats, or, when the last read is less than an interval old
// (a pass brought forward by an event), reuses it for the containers that still run.
func (sc *StatsCollector) statsFor(ctx context.Context, cl *Client, containers []Container) (stats []Stat, read bool) {
	sc.mu.RLock()
	fresh := !sc.statsAt.IsZero() && time.Since(sc.statsAt) < sc.interval*4/5
	last := sc.lastStats
	sc.mu.RUnlock()
	if fresh {
		running := make(map[string]bool, len(containers))
		for _, c := range containers {
			if strings.EqualFold(c.State, "running") {
				running[c.ID] = true
			}
		}
		out := make([]Stat, 0, len(last))
		for _, st := range last {
			if running[st.ID] {
				out = append(out, st)
			}
		}
		return out, false
	}
	stats = sc.collectStats(ctx, cl, containers)
	sc.mu.Lock()
	sc.lastStats, sc.statsAt = stats, time.Now()
	sc.mu.Unlock()
	return stats, true
}

func (sc *StatsCollector) collectStats(ctx context.Context, cl *Client, containers []Container) []Stat {
	var running []Container
	for _, c := range containers {
		if strings.EqualFold(c.State, "running") {
			running = append(running, c)
		}
	}
	if len(running) == 0 {
		return []Stat{}
	}

	type res struct {
		st     Stat
		sample CPUSample
	}
	jobs := make(chan Container, len(running))
	results := make(chan res, len(running))
	workers := min(maxStatWorkers, len(running))
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for c := range jobs {
				st, sample, err := cl.ContainerStatsAPI(ctx, c.ID, c.Name)
				if err == nil {
					results <- res{st, sample}
				}
			}
		}()
	}
	for _, c := range running {
		jobs <- c
	}
	close(jobs)
	wg.Wait()
	close(results)

	// CPU% is the change since this container's previous sample; a container seen for the first time
	// shows 0 (or what an older engine's precpu_stats gave) until the next pass.
	stats := make([]Stat, 0, len(running))
	sc.mu.Lock()
	prev := sc.cpuPrev
	next := make(map[string]CPUSample, len(running))
	for r := range results {
		if p, ok := prev[r.st.ID]; ok {
			if pct, ok := CPUPercent(p, r.sample); ok {
				r.st.CPU = pct
			}
		}
		next[r.st.ID] = r.sample
		stats = append(stats, r.st)
	}
	// Containers whose read failed this pass keep their sample, so one miss does not reset them.
	live := make(map[string]bool, len(running))
	for _, c := range running {
		live[c.ID] = true
	}
	for id, p := range prev {
		if _, ok := next[id]; !ok && live[id] {
			next[id] = p
		}
	}
	sc.cpuPrev = next
	sc.mu.Unlock()
	sort.SliceStable(stats, func(i, j int) bool { return stats[i].Name < stats[j].Name })
	return stats
}

// statusKey is what of a container's status text calls for a new inspect: its parenthesized parts,
// the health ("(healthy)", "(health: starting)"), exit code ("Exited (1) ...") or restart count, not
// its age ("Up 3 minutes"), which changes on its own every pass and made every inspect a miss.
func statusKey(status string) string {
	var b strings.Builder
	for {
		i := strings.IndexByte(status, '(')
		if i < 0 {
			break
		}
		j := strings.IndexByte(status[i:], ')')
		if j < 0 {
			break
		}
		b.WriteString(status[i : i+j+1])
		status = status[i+j+1:]
	}
	return b.String()
}

// isCrashLoop: Docker restarts it now, or it runs again only moments after several restarts. A
// container that is down for good is not looping, however often it restarted: see gaveUp.
func isCrashLoop(state string, ins ContainerInspectSummary) bool {
	if strings.EqualFold(state, "restarting") || ins.Restarting {
		return true
	}
	return ins.Running && ins.RestartCount >= 3 && time.Since(ins.StartedAt) < 10*time.Minute
}

// gaveUp: it crashed, was restarted, and is down now with nothing to start it again, as a service
// with restart: on-failure:5 is after its fifth try. Stopped by a signal (docker stop), or with Docker itself (255), is not a failure.
func gaveUp(state string, ins ContainerInspectSummary) bool {
	if ins.Running || ins.Restarting || strings.EqualFold(state, "restarting") || strings.EqualFold(state, "running") {
		return false
	}
	return ins.RestartCount > 0 && ins.ExitCode != 0 && ins.ExitCode != 143 && ins.ExitCode != 130 && ins.ExitCode != 255
}

func appendSampleFloat(buf []float64, v float64, limit int) []float64 {
	buf = append(buf, v)
	if len(buf) > limit {
		buf = buf[len(buf)-limit:]
	}
	return buf
}

func appendSampleInt64(buf []int64, v int64, limit int) []int64 {
	buf = append(buf, v)
	if len(buf) > limit {
		buf = buf[len(buf)-limit:]
	}
	return buf
}

// reachesContainers: the containers' own addresses are reached from here, the engine running on this
// machine's Linux kernel. Not with Docker Desktop (its VM), nor a rootless engine (a namespace of its own).
func reachesContainers(local bool, hostAddr string, info *Info) bool {
	return runtime.GOOS == "linux" && local && hostAddr == "localhost" && info != nil &&
		!info.Rootless && !strings.Contains(info.OS, "Docker Desktop")
}
