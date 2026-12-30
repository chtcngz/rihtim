package ownengine

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"path/filepath"
	"sync"
	"time"
)

// What would stop the setup is looked for before anything is installed: a company computer often has
// virtualization off, WSL forbidden, or a security program that lets no new program run. What can be
// read at once is told with the offer (look); the rest is tried as the setup's first step (tries).

// Codes of what a computer, or the company it belongs to, does not allow.
const (
	NestedOff    = "nested"     // a virtual machine that is not given virtualization
	WSLForbidden = "wsl-policy" // the company turned WSL off
	NoAdmin      = "no-admin"   // Windows refuses every administrator's question of this user
	AsksAdmin    = "asks-admin" // somebody else's password is needed once
	Blocked      = "blocked"    // a security program or a rule lets the helper not run
)

// Found is one thing in the way. One that does not stop the setup is only good to know before.
type Found struct {
	Code  string `json:"code"`
	Text  string `json:"text"`
	Stops bool   `json:"stops"`
	// The person may try all the same: Rıhtım may be wrong about it.
	Anyway bool `json:"anyway"`
}

// Facts are what is read of Windows, without changing anything and without asking for rights.
type Facts struct {
	Hypervisor bool // this Windows runs on one: its own (Hyper-V is on), or that of the computer it is a guest of
	Root       bool // it is its own, so virtual machines can be made
	Firmware   bool // the processor's virtualization is on and free to be used

	WSLForbidden bool
	WSL          string // the version that is installed; "" for none, or the old one that is a part of Windows

	Admin  bool // the user can say Yes to the administrator's question
	Denied bool // Windows answers the question itself with No for users who are no administrators
}

func (f Facts) found() (list []Found) {
	add := func(code, text string, stops bool) { list = append(list, Found{code, text, stops, stops}) }
	switch {
	case f.Root || f.Firmware:
	case f.Hypervisor:
		add(NestedOff, "this Windows is a virtual machine itself, and is not given virtualization", true)
	default:
		add(NoVirtualization, "the processor's virtualization is turned off", true)
	}
	if f.WSLForbidden {
		add(WSLForbidden, `AllowWSL is 0 in HKLM\Software\Policies\WSL`, true)
		return list // who may install it does not matter then
	}
	if !f.Admin && (f.WSL == "" || older(f.WSL, oldestWSL)) {
		if f.Denied {
			add(NoAdmin, "ConsentPromptBehaviorUser is 0: Windows gives this user no way to install WSL", true)
		} else {
			add(AsksAdmin, "WSL has to be installed or updated, and this Windows user is not an administrator", false)
		}
	}
	return list
}

// Look tells what is in the way of a setup on this computer. It changes nothing.
func Look() []Found {
	c := NewComputer("")
	if c == nil {
		return nil
	}
	list, err := (&Installer{Dir: Dir(), Computer: c}).look()
	if err != nil {
		note.Warn("the computer could not be looked at", "err", err)
	}
	return list
}

func (i *Installer) look() ([]Found, error) {
	build, arch, free, err := i.Computer.Check()
	if err != nil {
		return nil, err
	}
	var list []Found
	add := func(code, text string) { list = append(list, Found{Code: code, Text: text, Stops: true}) }
	if arch != "amd64" {
		add(OtherArch, "Rıhtım's engine is for 64-bit Intel and AMD processors, and this one is "+arch)
		return list, nil // nothing else counts, nor could it be read
	}
	if build < oldestWindows {
		add(OldWindows, fmt.Sprintf("Windows build %d is older than %d", build, oldestWindows))
	}
	if free < needsFree && i.missing() {
		add(DiskFull, fmt.Sprintf("%.1f GB is free on the disk, and the engine needs %d GB to begin with", float64(free)/(1<<30), needsFree>>30))
	}
	return append(list, i.Computer.Facts().found()...), nil
}

// computer is the setup's first step: nothing is installed before it is through.
func (i *Installer) computer(ctx context.Context, _ *Step) error {
	list, err := i.look()
	if err != nil {
		return err
	}
	for _, f := range list {
		i.say("%s: %s", f.Code, f.Text)
	}
	for _, f := range list {
		if f.Stops && !(f.Anyway && i.Anyway) {
			return &Problem{Code: f.Code, Text: f.Text}
		}
	}
	if !i.missing() {
		return nil // it came past these before
	}
	if err := i.Computer.TryHelper(ctx); err != nil {
		if !i.Anyway || ctx.Err() != nil {
			return err
		}
		i.say("%v", err)
	}
	if i.Package != "" { // nothing is downloaded
		return nil
	}
	return i.reach(ctx)
}

const reachFor = 15 * time.Second

// reach asks each place the files come from whether it lets them through: a company's network often
// does not, and WSL would be installed for nothing.
func (i *Installer) reach(ctx context.Context) error {
	client := i.Client
	if client == nil {
		client = webClient()
	}
	first, hosts := map[string]File{}, []string{}
	for _, f := range i.wanted() {
		u, err := url.Parse(f.URL)
		if err != nil {
			return err
		}
		if _, ok := first[u.Host]; !ok && !f.whole(filepath.Join(i.cache(), f.Name)) {
			first[u.Host] = f
			hosts = append(hosts, u.Host)
		}
	}
	said := make([]string, len(hosts))
	var all sync.WaitGroup
	for n, h := range hosts {
		all.Go(func() {
			var err error
			for range 2 { // one that was lost on the way is no answer
				if err = lets(ctx, client, first[h].URL); err == nil {
					return
				}
			}
			said[n] = fmt.Sprintf("%s: %v", h, err)
		})
	}
	all.Wait()
	if err := ctx.Err(); err != nil {
		return err
	}
	var rows []string
	for _, s := range said {
		if s != "" {
			rows = append(rows, s)
		}
	}
	if rows == nil {
		return nil
	}
	return &Problem{Code: NoNetwork, Text: "Docker's files cannot be downloaded from here", Rows: rows}
}

func lets(ctx context.Context, client *http.Client, address string) error {
	ctx, cancel := context.WithTimeout(ctx, reachFor)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, address, nil)
	if err != nil {
		return err
	}
	r, err := client.Do(req)
	if err != nil {
		return err
	}
	r.Body.Close()
	switch r.StatusCode { // others may only mean that it knows no such question; the download tells
	case http.StatusForbidden, http.StatusProxyAuthRequired, http.StatusUnavailableForLegalReasons:
		return fmt.Errorf("%s", r.Status)
	}
	return nil
}
