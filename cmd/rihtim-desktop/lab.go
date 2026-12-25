package main

import (
	"context"
	"errors"
	"time"

	"github.com/chtcngz/rihtim/internal/config"
	"github.com/chtcngz/rihtim/internal/i18n"
	"github.com/chtcngz/rihtim/internal/lab"
	"github.com/chtcngz/rihtim/internal/state"
)

// The Workspace Tools (frontend/lab.js): the map, the environments, the API explorer and the chaos
// tests. Each call names the workspace its view shows, and is refused once another one is open.

// LabTarget is a service, and one of its ports on this machine for the API explorer.
type LabTarget struct {
	Root, Service string
	Port          int
}

func (a *App) labLoad(root string) (*config.Config, state.State, error) {
	s, err := a.current()
	if err != nil {
		return nil, state.State{}, err
	}
	if root == "" || s.Root != root {
		return nil, state.State{}, errLabMoved()
	}
	return s.Load()
}

func errLabMoved() error { return errors.New(i18n.T("Another workspace was opened meanwhile")) }

// labStill refuses a result that took a while when its workspace is no longer the open one.
func (a *App) labStill(root string) error {
	if s, err := a.current(); err != nil || s.Root != root {
		return errLabMoved()
	}
	return nil
}

// LabInspect is what the workspace's configuration tells: its services, their links and variables.
func (a *App) LabInspect(root string) (lab.Model, error) {
	c, st, err := a.labLoad(root)
	if err != nil {
		return lab.Model{}, err
	}
	return lab.Inspect(c, st), nil
}

// LabCompare compares a service's configured environment with another service's ("service"), its
// container's ("container") or what its process reports ("report"). Values never leave Go.
func (a *App) LabCompare(t LabTarget, with, other string) ([]lab.Variable, error) {
	c, st, err := a.labLoad(t.Root)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(a.ctx, 15*time.Second)
	defer cancel()
	var rows []lab.Variable
	switch with {
	case "service":
		rows, err = lab.CompareServices(c, st, t.Service, other)
	case "container":
		rows, err = lab.CompareContainer(ctx, c, st, t.Service)
	case "report":
		rows, err = lab.CompareReport(ctx, c, st, t.Service)
	default:
		err = errors.New("unknown comparison: " + with)
	}
	if err != nil {
		return nil, err
	}
	return rows, a.labStill(t.Root)
}

// LabObserve samples the TCP connections a service's container has open to the others.
func (a *App) LabObserve(t LabTarget) ([]lab.Observation, error) {
	c, _, err := a.labLoad(t.Root)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(a.ctx, 15*time.Second)
	defer cancel()
	rows, err := lab.Observe(ctx, c, t.Service)
	if err != nil {
		return nil, err
	}
	return rows, a.labStill(t.Root)
}

// labPort refuses a port that is not the service's in the configuration as it is now.
func (a *App) labPort(t LabTarget) error {
	c, _, err := a.labLoad(t.Root)
	if err != nil {
		return err
	}
	if !lab.Allows(c, t.Service, t.Port) {
		return errors.New(i18n.F("Port %d is not %s's alone in this workspace's settings. Refresh the screen", t.Port, t.Service))
	}
	return nil
}

// LabDiscover lists what the service's OpenAPI document offers.
func (a *App) LabDiscover(t LabTarget, https bool) (lab.Spec, error) {
	if err := a.labPort(t); err != nil {
		return lab.Spec{}, err
	}
	return lab.Discover(a.ctx, t.Port, https)
}

// LabCall sends the request written in the API explorer to the service's port on this machine.
func (a *App) LabCall(t LabTarget, r lab.Request) (lab.Response, error) {
	if err := a.labPort(t); err != nil {
		return lab.Response{}, err
	}
	return lab.Call(a.ctx, t.Port, r)
}

// LabChaosStart begins a chaos test (lab.Chaos): the connections made through the address it gives
// are slow or cut for a while. client is the service that uses it, "" for one pointed there by hand;
// inside, both are containers and the port is the container's.
func (a *App) LabChaosStart(t LabTarget, client string, inside bool, f lab.Fault) (lab.ChaosSession, error) {
	c, st, err := a.labLoad(t.Root)
	if err != nil {
		return lab.ChaosSession{}, err
	}
	if !inside {
		if err := a.labPort(t); err != nil {
			return lab.ChaosSession{}, err
		}
	}
	s, err := a.current()
	if err != nil {
		return lab.ChaosSession{}, err
	}
	w := lab.Workspace{Config: c, State: st, StateDir: s.Store.Dir(), Image: a.relayImage}
	res, err := a.chaos.Start(a.ctx, w, lab.Way{Root: t.Root, Service: t.Service, Port: t.Port, Client: client, Docker: inside}, f)
	if err != nil {
		return res, err
	}
	if err := a.labStill(t.Root); err != nil {
		a.chaos.Close()
		return lab.ChaosSession{}, err
	}
	return res, nil
}

func (a *App) relayImage(ctx context.Context) (string, error) {
	if a.explorers == nil {
		return "", errors.New(i18n.T("Docker is not running"))
	}
	return a.explorers.RelayImage(ctx)
}

// LabChaos is the chaos test's address open now, with the test under way.
func (a *App) LabChaos() lab.ChaosSession { return a.chaos.Session() }

// LabChaosStop ends the test; what goes through its address goes on as usual.
func (a *App) LabChaosStop() (lab.ChaosSession, error) { return a.chaos.Stop() }

// LabChaosClose closes the address.
func (a *App) LabChaosClose() { a.chaos.Close() }
