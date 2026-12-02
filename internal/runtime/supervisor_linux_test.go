package runtime

import (
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"syscall"
	"testing"
	"time"
)

func TestRequestedWaitStatus(t *testing.T) {
	for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGINT} {
		if !requestedExit(reaped{}, sig) || !requestedExit(reaped{status: syscall.WaitStatus(sig)}, sig) {
			t.Fatal("requested wait status rejected")
		}
		for _, r := range []reaped{{status: syscall.WaitStatus(syscall.SIGKILL)}, {status: 1 << 8}, {err: syscall.ECHILD}} {
			if requestedExit(r, sig) {
				t.Fatal("nonmatching or failed wait status accepted")
			}
		}
	}
	if requestedExit(reaped{status: syscall.WaitStatus(syscall.SIGINT)}, syscall.SIGTERM) {
		t.Fatal("SIGINT matched SIGTERM")
	}
}

func TestReaperOwnsWait(t *testing.T) {
	notifications := make(chan os.Signal, 2)
	result := make(chan reaped, 1)
	r := new(readiness)
	r.pass()
	child := exec.Command("/bin/sh", "-c", "exit 17")
	must(t, child.Start())
	reader, writer, err := os.Pipe()
	must(t, err)
	defer reader.Close()
	defer writer.Close()
	descendant := exec.Command("/bin/sh", "-c", "read -r line; exit 13")
	descendant.Stdin = reader
	must(t, descendant.Start())
	defer child.Process.Release()
	defer descendant.Process.Release()
	ctx, cancel := context.WithCancel(t.Context())
	finished := make(chan struct{})
	allDone := make(chan struct{})
	go func() { reap(ctx, notifications, child.Process, r, result, allDone, childSignal{}); close(finished) }()
	defer func() { cancel(); <-finished }()
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	deadline := time.After(time.Second)
	haveDirect := false
	for {
		select {
		case got := <-result:
			if got.err != nil || got.status.ExitStatus() != 17 || r.ready() {
				t.Fatal("direct-child status was lost or admission stayed ready")
			}
			select {
			case <-allDone:
				t.Fatal("reaper completed while another child was alive")
			default:
			}
			must(t, writer.Close())
			haveDirect = true
		case <-allDone:
			if !haveDirect || syscall.Kill(descendant.Process.Pid, 0) != syscall.ESRCH {
				t.Fatal("wait owner did not reap the second child")
			}
			return
		case <-ticker.C:
			select {
			case notifications <- syscall.SIGCHLD:
			default:
			}
		case <-deadline:
			t.Fatal("reaper did not report direct child")
		}
	}
}

func TestShutdownWaitsForUpgradesAndEnforcesDeadline(t *testing.T) {
	for _, force := range []bool{false, true} {
		conn, other := net.Pipe()
		connections := &connectionSet{changed: make(chan struct{}, 1)}
		tracked := &trackedConn{conn, connections}
		connections.state(tracked, http.StateHijacked)
		wait, served := make(chan reaped, 1), make(chan error, 1)
		served <- http.ErrServerClosed
		wait <- reaped{status: syscall.WaitStatus(syscall.SIGTERM)}
		allDone := make(chan struct{})
		close(allDone)
		server := new(http.Server)
		if !force {
			go func() { time.Sleep(10 * time.Millisecond); tracked.Close() }()
		}
		if got := awaitShutdown(time.Now().Add(120*time.Millisecond), syscall.SIGTERM, server, connections, wait, allDone, served); got == force {
			t.Fatal("shutdown completed with the wrong deadline oracle")
		}
		if force {
			connections.force()
			other.SetReadDeadline(time.Now().Add(time.Second))
			if _, err := other.Read(make([]byte, 1)); err == nil {
				t.Fatal("forced upgraded connection survived")
			}
		}
		other.Close()
	}
}

func TestShutdownWaitsForAdmittedHTTPStream(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	must(t, err)
	defer listener.Close()
	release := make(chan struct{})
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, "first\n")
		w.(http.Flusher).Flush()
		select {
		case <-release:
			io.WriteString(w, "last\n")
		case <-ctx.Done():
		}
	})}
	defer server.Close()
	serving := make(chan error, 1)
	go func() { serving <- server.Serve(listener) }()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+listener.Addr().String(), nil)
	must(t, err)
	response, err := (&http.Client{Transport: directTransport()}).Do(req)
	must(t, err)
	defer response.Body.Close()
	first := make([]byte, len("first\n"))
	_, err = io.ReadFull(response.Body, first)
	must(t, err)
	if string(first) != "first\n" {
		t.Fatal("stream was not admitted")
	}
	wait := make(chan reaped, 1)
	wait <- reaped{status: syscall.WaitStatus(syscall.SIGTERM)}
	allDone, initiated := make(chan struct{}), make(chan struct{})
	close(allDone)
	server.RegisterOnShutdown(func() { close(initiated) })
	result := make(chan bool, 1)
	go func() {
		deadline, _ := ctx.Deadline()
		result <- awaitShutdown(deadline, syscall.SIGTERM, server, new(connectionSet), wait, allDone, serving)
	}()
	select {
	case <-initiated:
	case <-ctx.Done():
		t.Fatal("shutdown never started")
	}
	select {
	case <-result:
		t.Fatal("shutdown returned before the stream completed")
	default:
	}
	close(release)
	tail, err := io.ReadAll(response.Body)
	must(t, err)
	if string(tail) != "last\n" || !<-result {
		t.Fatal("admitted stream did not finish cleanly")
	}
}
