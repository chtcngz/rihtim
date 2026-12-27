# go-webview2, with fixes of Rıhtım's

A copy of [github.com/wailsapp/go-webview2](https://github.com/wailsapp/go-webview2) v1.0.22 (MIT, see `LICENSE`), the WebView2 binding under Wails 2. Only the packages the desktop app builds with are here. `go.work` puts it in place of the published one; `go.mod` keeps naming that version, so `go install …/cmd/rihtim@latest` works.

## Why

The published one ends the program (`os.Exit(1)`) when WebView2 refuses any call. It refuses to take the focus while a file dialog of the page is closing, so choosing or cancelling a file in datacc closed Rıhtım. No published version of this module has a fix; Wails 3's own copy (`webview2/v1.0.26`) was changed the same way.

## What is different

In `pkg/edge/chromium*.go`: a call of the open window that WebView2 refuses is logged and left (`callFailed`): focus, size, zoom, background, scripts, messages, keys, permissions, requests, developer tools. What the window cannot open without (`errorCallback`) still ends the program. A refused focus is tried again for up to three seconds (`focus.go`), so the page has the keyboard once the dialog is gone. `Focus` before there is a WebView does nothing. A page whose render process ended is loaded again (`reviveAt`, `Reload`), at most three times a minute; the browser's error page would stay in its place, without the window's title bar. The files are formatted with today's `gofmt`.

Tests: `chromium_failed_test.go`, and the published ones; `cookies_test.go` keeps to one thread now, without which it hung. They run on Windows: `go test github.com/wailsapp/go-webview2/pkg/edge`.

## Upgrading

When Wails asks for a newer go-webview2 (`cmd/rihtim-desktop/webview2_test.go` fails then), copy that version here and make the changes again, or drop this folder and `go.work` if it has them.
