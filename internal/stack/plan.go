package stack

import (
	"context"
	"io"
	"slices"
	"strings"
	"sync"

	"github.com/chtcngz/rihtim/internal/config"
)

// Plan is what an operation is about to do, told before docker compose says it line by line, so a
// screen can show what is still to come: a start pulls images, builds others, then starts services
// in the order they depend on each other. A list left nil says nothing about it.
type Plan struct {
	Project string `json:"project"`
	// The images to pull: those the engine lacks, or all of them on an update.
	Images []string `json:"images"`
	// The services whose image is built.
	Builds   []string      `json:"builds"`
	Services []PlanService `json:"services"`
}

// PlanService is a service to start.
type PlanService struct {
	Name string `json:"name"`
	// Its container's name where the workspace sets one ("": compose's own, project-name-1).
	Container string `json:"container"`
	Needs     []Need `json:"needs"`
	// Why its container is not started: "local" (it runs on the developer's machine), "port" (its
	// port is held by something else); "" where it is.
	Skip string `json:"skip"`
}

// Need is a service that another one waits for: until it is "started", "healthy" or "done".
type Need struct {
	Name  string `json:"name"`
	Until string `json:"until"`
}

// Planner is an output that also takes plans: the app's tasks.
type Planner interface{ Plan(Plan) }

func announce(out io.Writer, p Plan) {
	if to, ok := out.(Planner); ok {
		to.Plan(p)
	}
}

// Merge is p with what later tells anew.
func (p Plan) Merge(later Plan) Plan {
	if later.Project != "" {
		p.Project = later.Project
	}
	if later.Images != nil {
		p.Images = later.Images
	}
	if later.Builds != nil {
		p.Builds = later.Builds
	}
	if later.Services != nil {
		p.Services = later.Services
	}
	return p
}

// HasImage, where it is set, tells whether the engine has an image (set by the app with EnsureImage).
var HasImage func(ctx context.Context, image string) bool

// announceImages tells which of the images will be pulled. They are looked up side by side: over
// SSH each question takes a while.
func announceImages(ctx context.Context, c *config.Config, out io.Writer, always bool, images []string) {
	if _, ok := out.(Planner); !ok || !always && HasImage == nil {
		return
	}
	lacks := make([]bool, len(images))
	var wg sync.WaitGroup
	for i, image := range images {
		if always {
			lacks[i] = true
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			lacks[i] = !HasImage(ctx, image)
		}()
	}
	wg.Wait()
	pulled := []string{}
	for i, image := range images {
		if lacks[i] {
			pulled = append(pulled, image)
		}
	}
	announce(out, Plan{Project: c.Project, Images: pulled})
}

// startsOf are the services to start with what each waits for, in the order they can start (inOrder);
// the generated ones come last. skip: why some are not started (PlanService).
func startsOf(c *config.Config, targets []*config.Service, skip map[string]string) []PlanService {
	out := make([]PlanService, 0, len(targets))
	on := map[string]bool{}
	for _, svc := range targets {
		on[svc.Name] = true
	}
	for _, svc := range targets {
		name, _ := svc.Compose["container_name"].(string)
		if strings.Contains(name, "$") {
			name = ""
		}
		p := PlanService{Name: svc.Name, Container: name, Needs: []Need{}, Skip: skip[svc.Name]}
		for _, n := range needsOf(svc) {
			if on[n.Name] {
				p.Needs = append(p.Needs, n)
			}
		}
		out = append(out, p)
	}
	out = inOrder(out)
	for _, name := range generated(c) {
		if !on[name] {
			out = append(out, PlanService{Name: name, Needs: []Need{}})
		}
	}
	return out
}

// inOrder puts the services that wait for nothing first, then those that wait only for these, and so
// on: the list fills from the top as they start. Those that can start together keep their order.
func inOrder(services []PlanService) []PlanService {
	needs := make(map[string][]Need, len(services))
	for _, s := range services {
		needs[s.Name] = s.Needs
	}
	step := make(map[string]int, len(services))
	var stepOf func(name string) int
	stepOf = func(name string) int {
		if n, ok := step[name]; ok {
			return n
		}
		step[name] = 0 // ends a circle, which docker compose refuses by itself
		n := 0
		for _, need := range needs[name] {
			n = max(n, stepOf(need.Name)+1)
		}
		step[name] = n
		return n
	}
	for _, s := range services {
		stepOf(s.Name)
	}
	slices.SortStableFunc(services, func(a, b PlanService) int { return step[a.Name] - step[b.Name] })
	return services
}

func needsOf(svc *config.Service) []Need {
	var out []Need
	switch deps := svc.Compose["depends_on"].(type) {
	case map[string]any:
		for name, how := range deps {
			until := "started"
			if m, ok := how.(map[string]any); ok {
				switch m["condition"] {
				case "service_healthy":
					until = "healthy"
				case "service_completed_successfully":
					until = "done"
				}
			}
			out = append(out, Need{name, until})
		}
	case []any:
		for _, d := range deps {
			if name, ok := d.(string); ok {
				out = append(out, Need{name, "started"})
			}
		}
	}
	slices.SortFunc(out, func(a, b Need) int { return strings.Compare(a.Name, b.Name) })
	return out
}
