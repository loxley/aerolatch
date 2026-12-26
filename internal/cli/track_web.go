package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"aerolatch/internal/flight"
	"aerolatch/internal/trackweb"
)

// liveOpenCleanupGrace bounds how long shutdown waits for an opener that
// ignores its context after the live session has already ended.
const liveOpenCleanupGrace = 250 * time.Millisecond

// liveBrowserOpener opens the loopback capability URL in a local browser.
type liveBrowserOpener func(context.Context, string) error

type liveBrowserServer interface {
	URL() string
	Publish(flight.Snapshot)
	Serve(context.Context) error
	Close() error
}

type liveSnapshotRecorder interface {
	Write(flight.Snapshot) error
}

var newTrackLiveServer = func(options trackweb.LiveOptions) (liveBrowserServer, error) {
	return trackweb.NewLiveServer(options)
}

func trackLiveWebOptions(query, callsign, provider string, interval, timeout time.Duration, initial flight.Snapshot) trackweb.LiveOptions {
	return trackweb.LiveOptions{
		Query:    query,
		Callsign: callsign,
		Provider: provider,
		Interval: interval,
		Timeout:  timeout,
		Initial:  initial,
	}
}

var openTrackLiveBrowser liveBrowserOpener = defaultOpenTrackLiveBrowser

var newLiveBrowserCommand = func(ctx context.Context, name string, args ...string) *exec.Cmd {
	return exec.CommandContext(ctx, name, args...)
}

// liveBrowserOpenCommand selects an argument-only OS browser launcher. It
// never uses a shell, so capability URLs are passed as single arguments.
func liveBrowserOpenCommand(goos, rawURL string) (string, []string) {
	switch goos {
	case "windows":
		return "rundll32", []string{"url.dll,FileProtocolHandler", rawURL}
	case "darwin":
		return "open", []string{rawURL}
	default:
		return "xdg-open", []string{rawURL}
	}
}

func runLiveBrowserCommand(ctx context.Context, command *exec.Cmd) error {
	err := command.Run()
	if err != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

func defaultOpenTrackLiveBrowser(ctx context.Context, rawURL string) error {
	name, args := liveBrowserOpenCommand(runtime.GOOS, rawURL)
	return runLiveBrowserCommand(ctx, newLiveBrowserCommand(ctx, name, args...))
}

func liveCapabilityToken(rawURL string) string {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}
	path := strings.TrimSuffix(parsed.Path, "/")
	if !strings.HasPrefix(path, "/s/") {
		return ""
	}
	return strings.TrimPrefix(path, "/s/")
}

func redactLiveBrowserError(rawURL string, openErr error) error {
	if openErr == nil {
		return nil
	}
	message := strings.TrimSpace(openErr.Error())
	if rawURL != "" {
		message = strings.ReplaceAll(message, rawURL, "the live browser view URL")
	}
	if token := liveCapabilityToken(rawURL); token != "" {
		message = strings.ReplaceAll(message, token, "[redacted]")
	}
	if message == "" {
		message = "browser opener failed"
	}
	return errors.New(message)
}

func warnLiveBrowserOpenFailure(errOut io.Writer, rawURL string, openErr error) {
	message := redactLiveBrowserError(rawURL, openErr)
	if message == nil {
		message = errors.New("browser opener failed")
	}
	_, _ = fmt.Fprintf(errOut, "warning: could not open the live browser view automatically: %s\n", message)
}

// newLiveEmitter writes every tracker snapshot to the explicit recording
// before publishing it to the live browser server. Recording therefore covers
// the full session independently of live history eviction or browser clients.
func newLiveEmitter(server liveBrowserServer, recorder liveSnapshotRecorder) func(flight.Snapshot) error {
	return func(snapshot flight.Snapshot) error {
		if recorder != nil {
			if err := recorder.Write(snapshot); err != nil {
				return err
			}
		}
		server.Publish(snapshot)
		return nil
	}
}

// runTrackWeb serves the live page, optionally opens it, and runs the tracker
// until either the tracker or the server stops. Server failure cancels the
// tracker; tracker completion or cancellation stops and waits for the server.
func runTrackWeb(
	ctx context.Context,
	errOut io.Writer,
	server liveBrowserServer,
	recorder liveSnapshotRecorder,
	open liveBrowserOpener,
	track func(context.Context, func(flight.Snapshot) error) error,
) error {
	if server == nil {
		return errors.New("live browser view requires a server")
	}
	if track == nil {
		return errors.New("live browser view requires a tracker")
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	serveCtx, cancelServe := context.WithCancel(ctx)
	defer cancelServe()
	serveErrCh := make(chan error, 1)
	go func() { serveErrCh <- server.Serve(serveCtx) }()

	serverDone := false
	var serveErr error
	stopServer := func() error {
		cancelServe()
		if serverDone {
			return serveErr
		}
		serveErr = <-serveErrCh
		serverDone = true
		return serveErr
	}

	liveURL := server.URL()
	if _, err := fmt.Fprintf(errOut, "Live browser view: %s\n", liveURL); err != nil {
		_ = stopServer()
		return err
	}
	if err := ctx.Err(); err != nil {
		_ = stopServer()
		return err
	}

	openCtx, cancelOpen := context.WithCancel(ctx)
	defer cancelOpen()
	var openErrCh chan error
	openerDone := open == nil
	if open != nil {
		openErrCh = make(chan error, 1)
		go func() {
			openErrCh <- open(openCtx, liveURL)
		}()
	}

	trackCtx, cancelTrack := context.WithCancel(ctx)
	defer cancelTrack()
	emit := newLiveEmitter(server, recorder)
	trackErrCh := make(chan error, 1)
	go func() { trackErrCh <- track(trackCtx, emit) }()

	handleOpenerResult := func(err error) {
		openerDone = true
		if err == nil || openCtx.Err() != nil {
			return
		}
		warnLiveBrowserOpenFailure(errOut, liveURL, err)
	}

	trackDone := false
	var trackErr error
	for !trackDone || !serverDone {
		select {
		case err := <-serveErrCh:
			serveErr = err
			serverDone = true
			if !trackDone {
				cancelTrack()
			}
			cancelOpen()
		case err := <-trackErrCh:
			trackErr = err
			trackDone = true
			if !serverDone {
				cancelServe()
			}
			cancelOpen()
		case err := <-openErrCh:
			openErrCh = nil
			handleOpenerResult(err)
		}
	}
	if !openerDone && openErrCh != nil {
		cancelOpen()
		timer := time.NewTimer(liveOpenCleanupGrace)
		defer timer.Stop()
		select {
		case err := <-openErrCh:
			handleOpenerResult(err)
		case <-timer.C:
		}
	}
	return liveRunResult(ctx, serveErr, trackErr)
}

func liveRunResult(ctx context.Context, serveErr, trackErr error) error {
	serveFailed := serveErr != nil && !errors.Is(serveErr, context.Canceled)
	if serveFailed {
		if trackErr != nil && !errors.Is(trackErr, context.Canceled) && !errors.Is(trackErr, serveErr) {
			return errors.Join(serveErr, trackErr)
		}
		return serveErr
	}
	if trackErr != nil {
		if serveErr != nil && !errors.Is(serveErr, context.Canceled) && !errors.Is(serveErr, trackErr) {
			return errors.Join(trackErr, serveErr)
		}
		return trackErr
	}
	if serveErr != nil {
		return serveErr
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return nil
}
