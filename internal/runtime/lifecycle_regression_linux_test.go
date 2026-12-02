package runtime

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestStopCutoffWhileStartupStderrIsBlocked(t *testing.T) {
	const childMode = "TEST_BLOCKED_STARTUP_STDERR"
	if os.Getenv(childMode) == "1" {
		stops := make(chan os.Signal, 1)
		signal.Notify(stops, syscall.SIGTERM)
		watchStop(stops, new(readiness), 100*time.Millisecond, func() { os.Exit(1) })
		fmt.Fprintln(os.Stdout, "startup")
		event("state preflight passed")
		os.Exit(2)
	}
	reader, writer, err := os.Pipe()
	must(t, err)
	defer reader.Close()
	defer writer.Close()
	fd := int(writer.Fd())
	must(t, syscall.SetNonblock(fd, true))
	for {
		if _, err := syscall.Write(fd, []byte{'x'}); err == syscall.EAGAIN {
			break
		} else {
			must(t, err)
		}
	}
	must(t, syscall.SetNonblock(fd, false))
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestStopCutoffWhileStartupStderrIsBlocked$")
	cmd.Env = append(os.Environ(), childMode+"=1")
	cmd.Stderr = writer
	started, err := cmd.StdoutPipe()
	must(t, err)
	must(t, cmd.Start())
	marker := make([]byte, len("startup\n"))
	_, err = io.ReadFull(started, marker)
	must(t, err)
	if string(marker) != "startup\n" {
		t.Fatal("startup did not reach blocked stderr")
	}
	must(t, cmd.Process.Signal(syscall.SIGTERM))
	if err := cmd.Wait(); ctx.Err() != nil || cmd.ProcessState.ExitCode() != 1 {
		t.Fatalf("stop did not force bounded nonzero exit during blocked startup: %v", err)
	}
}

func TestQueuedProbeFatalWinsOverRequestedStop(t *testing.T) {
	ready := new(readiness)
	ready.pass()
	ready.ending.CompareAndSwap(0, probeFatal)
	ready.stop()
	sent := make(chan syscall.Signal, 1)
	accepted := make(chan bool, 1)
	accepted <- true
	want := "readiness failure limit reached"
	if got := requestedStopFailure(ready, &stopRequest{sig: syscall.SIGTERM}, childSignal{sent, accepted}, nil); got != want || len(sent) != 0 {
		t.Fatalf("pending fatal probe was relabeled: %q", got)
	}
}

func TestWaitableUnpublishedExitZeroIsNotRequested(t *testing.T) {
	reader, writer, err := os.Pipe()
	must(t, err)
	defer reader.Close()
	defer writer.Close()
	child := exec.Command("/bin/sh", "-c", "read -r line; exit 0")
	child.Stdin = reader
	must(t, child.Start())
	defer child.Process.Release()
	result, allDone := make(chan reaped, 1), make(chan struct{})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	signals := childSignal{make(chan syscall.Signal), make(chan bool)}
	go reap(ctx, nil, child.Process, new(readiness), result, allDone, signals)
	if !signals.send(syscall.SIGCONT, allDone) {
		t.Fatal("reaper did not confirm the child was initially live")
	}
	must(t, writer.Close())
	path := "/proc/" + strconv.Itoa(child.Process.Pid) + "/status"
	deadline := time.Now().Add(time.Second)
	for {
		b, err := os.ReadFile(path)
		must(t, err)
		if strings.Contains(string(b), "State:\tZ") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("child did not become waitable")
		}
		time.Sleep(time.Millisecond)
	}
	if len(result) != 0 || signals.send(syscall.SIGTERM, allDone) {
		t.Fatal("the already-waitable exit was not classified by the stop transition")
	}
	if got := <-result; got.err != nil || !got.status.Exited() || got.status.ExitStatus() != 0 {
		t.Fatal("unsolicited exit zero was lost")
	}
	<-allDone
}

func TestShutdownWaitsAcrossAdmittedUpgradeHandoff(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	must(t, err)
	defer listener.Close()
	ready := new(readiness)
	ready.pass()
	connections := &connectionSet{changed: make(chan struct{}, 1)}
	gap, release := make(chan struct{}), make(chan struct{})
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	srv := &http.Server{
		Handler: admitProxy(ready, connections, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			c, out, err := http.NewResponseController(w).Hijack()
			if err == nil {
				defer c.Close()
				out.WriteString("HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: fixture\r\n\r\nfinal frame")
				out.Flush()
			}
		})),
		ConnState: func(c net.Conn, state http.ConnState) {
			if state == http.StateHijacked {
				close(gap)
				<-release
			}
			connections.state(c, state)
		},
	}
	defer srv.Close()
	served := make(chan error, 1)
	go func() { served <- srv.Serve(trackedListener{listener, connections}) }()
	peer, err := net.DialTimeout("tcp4", listener.Addr().String(), time.Second)
	must(t, err)
	defer peer.Close()
	must(t, peer.SetDeadline(time.Now().Add(2*time.Second)))
	_, err = io.WriteString(peer, "GET / HTTP/1.1\r\nHost: localhost\r\nConnection: Upgrade\r\nUpgrade: fixture\r\n\r\n")
	must(t, err)
	select {
	case <-gap:
	case <-time.After(time.Second):
		t.Fatal("admitted request did not reach the hijack gap")
	}
	ready.stop()
	wait, allDone := make(chan reaped, 1), make(chan struct{})
	wait <- reaped{status: syscall.WaitStatus(syscall.SIGTERM)}
	close(allDone)
	if awaitShutdown(time.Now().Add(50*time.Millisecond), syscall.SIGTERM, srv, connections, wait, allDone, served) {
		t.Fatal("reported clean shutdown before the hijack was registered")
	}
	close(release)
	data, err := io.ReadAll(peer)
	must(t, err)
	if !strings.HasSuffix(string(data), "final frame") {
		t.Fatal("admitted handshake did not finish")
	}
}
