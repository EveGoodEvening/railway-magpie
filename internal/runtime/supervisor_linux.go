package runtime

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"time"
)

const shutdownBudget = 25 * time.Second

// Keep time to kill and reap even separate-session descendants before the
// hard exit. If quiescence cannot be proved, the persistent fence stays set.
const forcedReapReserve = 750 * time.Millisecond

type stopRequest struct {
	done     chan struct{}
	sig      syscall.Signal
	deadline time.Time
}

func watchStop(signals <-chan os.Signal, ready *readiness, budget time.Duration, abort func()) *stopRequest {
	request := &stopRequest{done: make(chan struct{})}
	go func() {
		request.sig = (<-signals).(syscall.Signal)
		request.deadline = time.Now().Add(budget)
		// Independent of the startup/supervisor goroutine and all output.
		time.AfterFunc(time.Until(request.deadline), abort)
		ready.stop()
		close(request.done)
	}()
	return request
}

func (s *stopRequest) pending() bool {
	select {
	case <-s.done:
		return true
	default:
		return false
	}
}

func Run() int {
	if os.Getpid() != 1 {
		event("private container PID 1 required")
		return 1
	}
	ready := new(readiness)
	stops := make(chan os.Signal, 1)
	signal.Notify(stops, syscall.SIGTERM, syscall.SIGINT)
	// No logging, cleanup, or blocking syscall before exit_group. Namespace
	// teardown is the final backstop; the durable fence covers that interval.
	request := watchStop(stops, ready, shutdownBudget, func() { os.Exit(1) })
	if os.Geteuid() != 0 {
		event(errCredentials.Error())
		return 1
	}
	if !validKey(os.Getenv("MAGPIE_WEB_KEY")) {
		event("web key missing or invalid")
		return 1
	}
	port, ok := publicPort()
	if !ok {
		event("public port invalid")
		return 1
	}
	root, err := openMount()
	if err != nil {
		event(errMount.Error())
		return 1
	}
	// None of the writer lock descriptors are closed before PID 1 exits.

	if lockMount(root) != nil {
		event(errLock.Error())
		return 1
	}
	lock, err := acquireLock(root)
	if err != nil {
		event(err.Error())
		return 1
	}
	if err = checkWriterFence(lock); err == nil {
		err = prepare(root, lock)
	}
	if err != nil {
		event(err.Error())
		return 1
	}
	if request.pending() {
		return 1
	}
	// Linux credential changes apply to all Go threads. Keep PID 1's
	// signal watcher, absolute deadline, and CLOEXEC locks in this image.
	if err = dropGroupCredentials(); err != nil {
		event(err.Error())
		return 1
	}
	event("bootstrap group credentials applied")
	if err = dropUserCredentials(); err != nil {
		event(err.Error())
		return 1
	}
	if err = verifyWriterVolume(root, lock); err != nil {
		event(err.Error())
		return 1
	}
	event("bootstrap credentials verified")
	if request.pending() {
		return 1
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	validated := make(chan error, 1)
	go func() { validated <- preflight(ctx, root) }()
	select {
	case err := <-validated:
		if err != nil {
			event(err.Error())
			return 1
		}
	case <-request.done:
		cancel()
		event("stopped during state preflight")
		<-validated
		return 1
	}
	event("state preflight passed")
	return supervise(port, request, ready, lock, root)
}

type reaped struct {
	status syscall.WaitStatus
	err    error
}

type childSignal struct {
	request  chan syscall.Signal
	accepted chan bool
}

func (s childSignal) send(sig syscall.Signal, allDone <-chan struct{}) bool {
	select {
	case s.request <- sig:
		return <-s.accepted
	case <-allDone:
		return false
	}
}

func requestedStopFailure(ready *readiness, request *stopRequest, signals childSignal, allDone <-chan struct{}) string {
	switch {
	case ready.ending.Load() == probeFatal:
		return "readiness failure limit reached"
	case !ready.ever.Load() && !request.deadline.Add(-shutdownBudget).Before(ready.startupDeadline):
		return "startup readiness deadline exceeded"
	case !signals.send(request.sig, allDone):
		return "child exited unexpectedly"
	}
	return ""
}

// One kernel wait owner reaps the direct child and every adopted descendant.
// ECHILD covers this wait tree, not container exec or other out-of-band writers.
// Do not use Cmd.Wait for this child: it could race the shared wait.
func reap(ctx context.Context, notifications <-chan os.Signal, child *os.Process, ready *readiness, result chan<- reaped, allDone chan<- struct{}, signals childSignal) {
	reported := false
	var pending syscall.Signal
	for {
		var status syscall.WaitStatus
		pid, err := syscall.Wait4(-1, &status, syscall.WNOHANG|syscall.WALL, nil)
		switch {
		case err == syscall.EINTR:
			continue
		case pid == child.Pid || err != nil && !reported:
			ready.stop()
			result <- reaped{status, err}
			reported = true
		}
		if pid > 0 {
			continue
		}
		if pending != 0 {
			// A send to an unreaped zombie can succeed. Use this same
			// wait owner to check for a waitable child at the transition.
			signals.accepted <- !reported && child.Signal(pending) == nil
			pending = 0
		}
		if err == syscall.ECHILD {
			close(allDone)
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-notifications:
		case pending = <-signals.request:
		}
	}
}

func supervise(port string, request *stopRequest, ready *readiness, lock, mount int) int {
	if request.pending() {
		return 1
	}
	listener, err := net.Listen("tcp4", "0.0.0.0:"+port)
	if err != nil {
		event("public listener failed")
		return 1
	}
	defer listener.Close()
	ready.startupDeadline = time.Now().Add(startupTimeout)
	connections := &connectionSet{changed: make(chan struct{}, 1)}
	server := &http.Server{
		Handler: application(ready, connections), ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 60 * time.Second,
		MaxHeaderBytes: 32 << 10, ErrorLog: nullLogger, ConnState: connections.state,
	}
	serverDone := make(chan error, 1)
	go func() { serverDone <- server.Serve(trackedListener{listener, connections}) }()

	notifications := make(chan os.Signal, 1)
	signal.Notify(notifications, syscall.SIGCHLD)
	defer signal.Stop(notifications)
	child := exec.Command("/magpie", "web", "--addr", "127.0.0.1:3430", "--no-open")
	child.Env = backendEnv()
	child.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if request.pending() {
		server.Close()
		return 1
	}
	if setWriterFence(lock, '1') != nil || syscall.Fsync(mount) != nil {
		event(errWriterFence.Error())
		return 1
	}
	clearFence := func() bool {
		if setWriterFence(lock, '0') != nil {
			event(errWriterFence.Error())
			return false
		}
		return true
	}
	if request.pending() {
		server.Close()
		clearFence()
		return 1
	}
	if child.Start() != nil {
		event("child start failed")
		server.Close()
		clearFence()
		return 1
	}
	defer child.Process.Release()
	event("child started")
	pid := child.Process.Pid
	wait := make(chan reaped, 1)
	allDone := make(chan struct{})
	reapCtx, stopReaping := context.WithCancel(context.Background())
	defer stopReaping()
	signals := childSignal{make(chan syscall.Signal), make(chan bool)}
	go reap(reapCtx, notifications, child.Process, ready, wait, allDone, signals)

	probeCtx, stopProbing := context.WithCancel(context.Background())
	defer stopProbing()
	failed := make(chan struct{}, 1)
	go monitor(probeCtx, ready, pid, failed)
	startup := time.NewTimer(time.Until(ready.startupDeadline))
	defer startup.Stop()
	for {
		var forceDeadline time.Time
		select {
		case <-request.done:
			forceDeadline = request.deadline
			stopProbing()
			if failure := requestedStopFailure(ready, request, signals, allDone); failure != "" {
				event(failure)
			} else {
				listener.Close()
				event("requested shutdown")
				if awaitShutdown(request.deadline.Add(-forcedReapReserve), request.sig, server, connections, wait, allDone, serverDone) {
					if clearFence() {
						event("child shutdown completed")
						return 0
					}
					return 1
				}
			}
		case <-wait:
			event("child exited unexpectedly")
		case <-serverDone:
			event("public server failed")
		case <-failed:
			event("readiness failure limit reached")
		case <-startup.C:
			if ready.ever.Load() {
				continue
			}
			event("startup readiness deadline exceeded")
		}
		ready.stop()
		stopProbing()
		if forceDeadline.IsZero() {
			forceDeadline = time.Now().Add(forcedReapReserve)
		}
		forceStop(server, connections)
		timer := time.NewTimer(time.Until(forceDeadline))
		select {
		case <-allDone:
			clearFence()
		case <-timer.C:
		}
		timer.Stop()
		return 1
	}
}

func requestedExit(result reaped, sig syscall.Signal) bool {
	return result.err == nil && (result.status.Exited() && result.status.ExitStatus() == 0 || result.status.Signaled() && result.status.Signal() == sig)
}

func awaitShutdown(deadline time.Time, sig syscall.Signal, server *http.Server, connections *connectionSet, wait <-chan reaped, reapedAll <-chan struct{}, serve <-chan error) bool {
	ctx, cancel := context.WithDeadline(context.Background(), deadline)
	defer cancel()
	drained := make(chan error, 1)
	go func() { drained <- server.Shutdown(ctx) }()
	childDone, allDone, httpDone, listenerDone := false, false, false, false
	for {
		if !time.Now().Before(deadline) {
			event("shutdown drain budget exhausted")
			return false
		}
		if childDone && allDone && httpDone && listenerDone && connections.empty() {
			return true
		}
		select {
		case <-ctx.Done():
			event("shutdown drain budget exhausted")
			return false
		case result := <-wait:
			if !requestedExit(result, sig) {
				event("child shutdown failed")
				return false
			}
			childDone = true
			wait = nil
		case err := <-drained:
			if errors.Is(err, context.DeadlineExceeded) {
				event("shutdown drain budget exhausted")
				return false
			}
			if err != nil && !errors.Is(err, net.ErrClosed) {
				event("HTTP shutdown failed")
				return false
			}
			httpDone = true
		case err := <-serve:
			if !errors.Is(err, http.ErrServerClosed) && !errors.Is(err, net.ErrClosed) {
				event("public server failed during shutdown")
				return false
			}
			listenerDone = true
			serve = nil
		case <-connections.changed:
		case <-reapedAll:
			allDone = true
			reapedAll = nil
		}
	}
}

func forceStop(server *http.Server, connections *connectionSet) {
	// PID 1 is excluded from kill(-1). Unlike killing the direct child's
	// group this also reaches separate sessions under the runtime UID.
	// Only the wait owner's ECHILD proves the supervised tree is gone.
	if syscall.Kill(-1, syscall.SIGKILL) != nil {
		event("namespace force signal failed")
	}
	go server.Close()
	go connections.force()
}
