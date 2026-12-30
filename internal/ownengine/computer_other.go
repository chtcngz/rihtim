//go:build !windows

package ownengine

import (
	"context"
	"errors"
	"net"
	"net/http"
	"path/filepath"
)

var errWindows = errors.New("Rıhtım's own engine is for Windows")

// Replaced in tests.
var dialPipe = func(context.Context, string) (net.Conn, error) { return nil, errWindows }

// HelperFlag is what the app is run with to be the helper.
const HelperFlag = "--engine-helper"

// TryFlag is what the app is run with to see whether it may run: it ends at once.
const TryFlag = "--engine-try"

func RunHelper(string, func() bool) error  { return errWindows }
func Launch(context.Context, string) error { return errWindows }
func Remove(context.Context) error         { return errWindows }
func NewComputer(string) Computer          { return nil }
func UsePath()                             {}

func diskFolder() string       { return filepath.Join(Dir(), "disk") }
func Drives() ([]Drive, error) { return nil, errWindows }

var systemProxy = http.ProxyFromEnvironment
