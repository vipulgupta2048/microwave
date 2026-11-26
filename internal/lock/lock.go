// Package lock decides who may use the one VM at the same time. Agents
// share it instead of queueing, as long as their runs can't disturb each
// other:
//
//	text     commands over SSH (exec, cp). Each has its own script file and
//	         shell, so any number run together.
//	desktop  real terminal windows (term ...). One desktop, one keyboard
//	         focus, one clipboard: one at a time, alongside text runs.
//	admin    setup, bench, reset (change the VM for everyone): alone.
//
// State lives under config.Home: holders/<pid>-<seq>.json per lease (one
// process may hold several, e.g. an MCP server serving concurrent calls),
// vm.lock (a flock(2) file) around every check-and-change, and vm.keep
// when the VM was started on purpose and should be left up.
package lock

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/vipulgupta2048/microwave/internal/config"
)

// Mode is how a user touches the VM.
type Mode string

// The three kinds of VM users.
const (
	ModeText    Mode = "text"
	ModeDesktop Mode = "desktop"
	ModeAdmin   Mode = "admin"
)

// Holder is one live user of the VM.
type Holder struct {
	PID int `json:"pid"`
	// Seq tells apart the leases of one process: the pid alone is not an
	// identity when concurrent MCP calls share a process.
	Seq     uint64 `json:"seq"`
	Purpose string `json:"purpose"`
	Mode    Mode   `json:"mode"`
	// At is the unix time in milliseconds the holder registered.
	At int64 `json:"at"`
	// Waiting holders are registered so the last active user out doesn't
	// stop a VM someone is about to use, but they don't block anyone.
	Waiting bool `json:"waiting"`
}

// AcquireOpts configures Acquire.
type AcquireOpts struct {
	Purpose string
	Mode    Mode
	// Keep writes vm.keep so the VM is left up when the lease ends.
	Keep bool
	// Wait is how long to wait for a conflicting user to leave. Zero means
	// fail at the first conflict.
	Wait time.Duration
	// Log receives "waiting for ..." notices; may be nil.
	Log func(string)
}

// Release leaves the VM's users. When this was the last user, onLast (may
// be nil) runs under the mutex, e.g. to stop the VM. Calling it again is a
// no-op.
type Release func(onLast func() error) error

// ErrBusy is wrapped by Acquire's error when a conflicting user outlasts
// the wait. The CLI maps it to exit code 2.
var ErrBusy = errors.New("VM busy")

// pollInterval is how often a waiting Acquire rechecks; mutexPoll is the
// same for the mutex; releaseWait bounds how long Release waits for the
// mutex. Variables so tests can shorten them.
var (
	pollInterval = 3 * time.Second
	mutexPoll    = 250 * time.Millisecond
	releaseWait  = 30 * time.Minute
)

// holderSeq numbers this process's leases.
var holderSeq atomic.Uint64

func pidAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

func holderFile(pid int, seq uint64) string {
	return filepath.Join(config.Paths().Holders, fmt.Sprintf("%d-%d.json", pid, seq))
}

// pidOfHolderFile reads the pid prefix of "<pid>-<seq>.json" (a legacy
// "<pid>.json" works too). ok is false for anything else, e.g. a temp file.
func pidOfHolderFile(name string) (pid int, ok bool) {
	base, found := strings.CutSuffix(name, ".json")
	if !found {
		return 0, false
	}
	prefix, _, _ := strings.Cut(base, "-")
	pid, err := strconv.Atoi(prefix)
	return pid, err == nil && pid > 0
}

func readHolder(path string) (Holder, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Holder{}, false
	}
	var holder Holder
	if json.Unmarshal(data, &holder) != nil {
		return Holder{}, false
	}
	return holder, true
}

// List returns the live users of the VM; files of dead processes are
// removed (the pid comes from the file name, so a torn file of a dead
// process is pruned too).
func List() []Holder {
	dir := config.Paths().Holders
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var live []Holder
	for _, entry := range entries {
		pid, ok := pidOfHolderFile(entry.Name())
		if !ok {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		if !pidAlive(pid) {
			_ = os.Remove(path)
			continue
		}
		if holder, readable := readHolder(path); readable {
			live = append(live, holder)
		}
	}
	return live
}

// tryLock takes the flock without blocking; false means someone holds it.
func tryLock(file *os.File) (bool, error) {
	err := unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, unix.EWOULDBLOCK) || errors.Is(err, unix.EINTR) {
		return false, nil
	}
	return false, fmt.Errorf("flock %s: %w", file.Name(), err)
}

// WithMutex runs fn while holding the VM mutex, an exclusive flock(2) on
// config.Paths().MutexFile polled until wait is up. The kernel drops the
// lock when its holder exits or crashes, so there is no stale owner to
// detect and steal from (the old mkdir mutex raced between two waiters
// stealing). Each call opens its own file description, so callers in one
// process exclude each other too. The mutex is held across VM start, so
// waits can be long.
func WithMutex(ctx context.Context, wait time.Duration, fn func() error) error {
	paths := config.Paths()
	if err := config.EnsureHome(); err != nil {
		return err
	}
	file, err := os.OpenFile(paths.MutexFile, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return fmt.Errorf("open %s: %w", paths.MutexFile, err)
	}
	// Closing releases the lock; the file itself stays (unlinking it would
	// let two holders lock different inodes).
	defer file.Close()
	deadline := time.Now().Add(wait)
	for {
		taken, err := tryLock(file)
		if err != nil {
			return err
		}
		if taken {
			return fn()
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("VM mutex %s still held after %s", paths.MutexFile, wait)
		}
		if err := sleep(ctx, mutexPoll); err != nil {
			return err
		}
	}
}

func sleep(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// Conflict returns the holder that stops me from joining others now, or nil
// when I can. Rules: an admin run is alone; a desktop run shares only with
// text runs (one desktop, one keyboard focus). Callers pass active holders:
// not themselves, not waiting ones.
func Conflict(me Holder, others []Holder) *Holder {
	for i := range others {
		if others[i].Mode == ModeAdmin {
			return &others[i]
		}
	}
	if me.Mode == ModeAdmin && len(others) > 0 {
		return &others[0]
	}
	if me.Mode != ModeDesktop {
		return nil
	}
	for i := range others {
		if others[i].Mode == ModeDesktop {
			return &others[i]
		}
	}
	return nil
}

// Keep reports whether a user asked for the VM to be left up.
func Keep() bool {
	_, err := os.Stat(config.Paths().KeepMarker)
	return err == nil
}

// SetKeep writes or removes the vm.keep marker.
func SetKeep(on bool) error {
	marker := config.Paths().KeepMarker
	if !on {
		if err := os.Remove(marker); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("remove %s: %w", marker, err)
		}
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(marker), 0o700); err != nil {
		return fmt.Errorf("create %s: %w", filepath.Dir(marker), err)
	}
	if err := os.WriteFile(marker, []byte(strconv.Itoa(os.Getpid())), 0o600); err != nil {
		return fmt.Errorf("write %s: %w", marker, err)
	}
	return nil
}

// keepHostAwake holds an idle-sleep assertion while we use the VM: a
// sleeping Mac freezes the guest and every timer here, so a cold boot then
// "never" reaches SSH and deadlines fire on wake. `-w` ends it if this
// process dies. Returns a stop func (never nil).
func keepHostAwake() func() {
	if runtime.GOOS != "darwin" {
		return func() {}
	}
	cmd := exec.Command("caffeinate", "-i", "-w", strconv.Itoa(os.Getpid()))
	if cmd.Start() != nil {
		return func() {}
	}
	return func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}
}

// awake refcounts the leases of this process so one caffeinate serves them
// all (an MCP server serves many calls from one pid).
var awake struct {
	sync.Mutex
	count int
	stop  func()
}

func beginAwake() {
	awake.Lock()
	defer awake.Unlock()
	if awake.count == 0 {
		awake.stop = keepHostAwake()
	}
	awake.count++
}

func endAwake() {
	awake.Lock()
	defer awake.Unlock()
	awake.count--
	if awake.count == 0 {
		awake.stop()
	}
}

func removeHolder(me Holder) {
	_ = os.Remove(holderFile(me.PID, me.Seq))
}

// writeHolder writes the holder file through a rename, so a concurrent
// List never reads half of it.
func writeHolder(me Holder) error {
	data, err := json.Marshal(me)
	if err != nil {
		return fmt.Errorf("encode holder: %w", err)
	}
	path := holderFile(me.PID, me.Seq)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("write holder: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("write holder: %w", err)
	}
	return nil
}

// register writes this lease's holder file, or reports the blocker. Runs
// under the mutex. Only this lease itself is left out of the conflict
// check: another lease of the same process is a different user.
func register(me Holder, keep bool) (*Holder, error) {
	paths := config.Paths()
	if err := os.MkdirAll(paths.Holders, 0o700); err != nil {
		return nil, fmt.Errorf("create %s: %w", paths.Holders, err)
	}
	var others []Holder
	for _, other := range List() {
		isMe := other.PID == me.PID && other.Seq == me.Seq
		if !isMe && !other.Waiting {
			others = append(others, other)
		}
	}
	blocker := Conflict(me, others)
	// Waiting users are registered too, so the last active user out doesn't
	// stop a VM someone is about to use.
	me.Waiting = blocker != nil
	if err := writeHolder(me); err != nil {
		return nil, err
	}
	if blocker != nil || !keep {
		return blocker, nil
	}
	return nil, SetKeep(true)
}

// Acquire joins the VM's users, waiting (up to o.Wait) while a conflicting
// run holds it. While held it also keeps the Mac awake (`caffeinate`).
// Holder files are not removed on a crash: List prunes dead pids.
func Acquire(ctx context.Context, o AcquireOpts) (Release, error) {
	me := Holder{PID: os.Getpid(), Seq: holderSeq.Add(1), Purpose: o.Purpose, Mode: o.Mode, At: time.Now().UnixMilli()}
	deadline := time.Now().Add(o.Wait)
	announced := 0
	for {
		var blocker *Holder
		err := WithMutex(ctx, 30*time.Minute, func() (err error) {
			blocker, err = register(me, o.Keep)
			return err
		})
		if err != nil {
			removeHolder(me)
			return nil, err
		}
		if blocker == nil {
			break
		}
		if time.Now().After(deadline) {
			removeHolder(me)
			return nil, fmt.Errorf("%w: pid %d (%s, %s) can't share it with this %s run",
				ErrBusy, blocker.PID, blocker.Purpose, blocker.Mode, o.Mode)
		}
		if o.Log != nil && announced != blocker.PID {
			o.Log(fmt.Sprintf("waiting for pid %d (%s, %s) to finish", blocker.PID, blocker.Purpose, blocker.Mode))
		}
		announced = blocker.PID
		if err := sleep(ctx, pollInterval); err != nil {
			removeHolder(me)
			return nil, err
		}
	}
	return newRelease(me), nil
}

// newRelease starts the lease's keep-awake and returns its Release. It
// removes only its own holder file, and does so even when the mutex cannot
// be taken: a lease that cannot leave would block everyone behind it until
// this process dies.
func newRelease(me Holder) Release {
	beginAwake()
	var once sync.Once
	return func(onLast func() error) error {
		var result error
		once.Do(func() {
			defer endAwake()
			result = WithMutex(context.Background(), releaseWait, func() error {
				removeHolder(me)
				if len(List()) > 0 || onLast == nil {
					return nil
				}
				return onLast()
			})
			removeHolder(me)
		})
		return result
	}
}
