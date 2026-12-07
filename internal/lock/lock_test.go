package lock

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/vipulgupta2048/microwave/internal/config"
)

func home(t *testing.T) {
	t.Helper()
	t.Setenv("MICROWAVE_HOME", t.TempDir())
}

func deadPID(t *testing.T) int {
	t.Helper()
	cmd := exec.Command("true")
	if err := cmd.Run(); err != nil {
		t.Skipf("cannot run true: %v", err)
	}
	return cmd.Process.Pid
}

func TestConflict(t *testing.T) {
	text := Holder{PID: 1, Mode: ModeText}
	desktop := Holder{PID: 2, Mode: ModeDesktop}
	admin := Holder{PID: 3, Mode: ModeAdmin}
	tests := []struct {
		name   string
		me     Holder
		others []Holder
		want   int
	}{
		{"empty", Holder{Mode: ModeAdmin}, nil, 0},
		{"text with text", Holder{Mode: ModeText}, []Holder{text, text}, 0},
		{"text with desktop", Holder{Mode: ModeText}, []Holder{desktop}, 0},
		{"desktop with text", Holder{Mode: ModeDesktop}, []Holder{text}, 0},
		{"desktop with desktop", Holder{Mode: ModeDesktop}, []Holder{text, desktop}, 2},
		{"text behind admin", Holder{Mode: ModeText}, []Holder{text, admin}, 3},
		{"desktop behind admin", Holder{Mode: ModeDesktop}, []Holder{desktop, admin}, 3},
		{"admin alone", Holder{Mode: ModeAdmin}, []Holder{text}, 1},
		{"admin behind admin", Holder{Mode: ModeAdmin}, []Holder{admin}, 3},
	}
	for _, tc := range tests {
		got := Conflict(tc.me, tc.others)
		if tc.want == 0 {
			if got != nil {
				t.Errorf("%s: got %+v, want nil", tc.name, *got)
			}
			continue
		}
		if got == nil || got.PID != tc.want {
			t.Errorf("%s: got %v, want pid %d", tc.name, got, tc.want)
		}
	}
}

// holdFlock takes the mutex file's flock from outside WithMutex, as
// another process would; the returned func releases it.
func holdFlock(t *testing.T) (release func()) {
	t.Helper()
	if err := os.MkdirAll(config.Paths().Home, 0o700); err != nil {
		t.Fatal(err)
	}
	file, err := os.OpenFile(config.Paths().MutexFile, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if err := unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	return func() { file.Close() }
}

func TestWithMutexWaitsWhileHeldAndRunsAfterRelease(t *testing.T) {
	home(t)
	release := holdFlock(t)
	if err := WithMutex(context.Background(), 50*time.Millisecond, func() error { return nil }); err == nil {
		t.Fatal("expected a timeout while another holder has the flock")
	}
	release()
	ran := false
	if err := WithMutex(context.Background(), time.Second, func() error { ran = true; return nil }); err != nil || !ran {
		t.Fatalf("ran=%v err=%v", ran, err)
	}
}

// The old mkdir mutex was stolen from a dead owner by renaming it, which
// two waiters could race. A flock dies with its holder, so a lock file left
// on disk by a crashed process never blocks anyone.
func TestWithMutexIgnoresALeftoverLockFile(t *testing.T) {
	home(t)
	release := holdFlock(t)
	release()
	if err := WithMutex(context.Background(), time.Second, func() error { return nil }); err != nil {
		t.Fatalf("a lock file nobody holds must not block: %v", err)
	}
}

func TestWithMutexExcludesConcurrentCallers(t *testing.T) {
	home(t)
	old := mutexPoll
	mutexPoll = time.Millisecond
	defer func() { mutexPoll = old }()
	var inside, overlaps atomic.Int32
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := WithMutex(context.Background(), 10*time.Second, func() error {
				if inside.Add(1) > 1 {
					overlaps.Add(1)
				}
				time.Sleep(2 * time.Millisecond)
				inside.Add(-1)
				return nil
			})
			if err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if overlaps.Load() != 0 {
		t.Errorf("%d callers ran inside the mutex together", overlaps.Load())
	}
}

func TestWithMutexStopsWaitingWhenContextEnds(t *testing.T) {
	home(t)
	release := holdFlock(t)
	defer release()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if err := WithMutex(ctx, time.Minute, func() error { return nil }); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want the context's deadline", err)
	}
}

func TestListPrunesDeadHolders(t *testing.T) {
	home(t)
	dir := config.Paths().Holders
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	dead := deadPID(t)
	write := func(name string, pid int) {
		body := `{"pid":` + strconv.Itoa(pid) + `,"purpose":"t","mode":"text","at":1}`
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(strconv.Itoa(dead)+"-1.json", dead)
	write(strconv.Itoa(dead)+"-2.json", dead)
	write(strconv.Itoa(os.Getpid())+"-7.json", os.Getpid())
	live := List()
	if len(live) != 1 || live[0].PID != os.Getpid() {
		t.Fatalf("List = %+v", live)
	}
	for _, seq := range []string{"1", "2"} {
		if _, err := os.Stat(filepath.Join(dir, strconv.Itoa(dead)+"-"+seq+".json")); !os.IsNotExist(err) {
			t.Errorf("dead holder file %s should be removed", seq)
		}
	}
}

func TestPidOfHolderFile(t *testing.T) {
	tests := map[string]struct {
		pid int
		ok  bool
	}{
		"123-4.json":     {123, true},
		"123.json":       {123, true},
		"123-4.json.tmp": {0, false},
		"x-1.json":       {0, false},
		"0-1.json":       {0, false},
	}
	for name, want := range tests {
		if pid, ok := pidOfHolderFile(name); pid != want.pid || ok != want.ok {
			t.Errorf("%s: got (%d, %v), want (%d, %v)", name, pid, ok, want.pid, want.ok)
		}
	}
}

func TestAcquireReleaseAndKeep(t *testing.T) {
	home(t)
	ctx := context.Background()
	release, err := Acquire(ctx, AcquireOpts{Purpose: "test", Mode: ModeText, Keep: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(List()) != 1 || !Keep() {
		t.Fatalf("holders=%v keep=%v", List(), Keep())
	}
	last := false
	if err := release(func() error { last = true; return nil }); err != nil {
		t.Fatal(err)
	}
	if !last || len(List()) != 0 {
		t.Errorf("onLast=%v holders=%v", last, List())
	}
	if err := release(func() error { t.Error("second release must be a no-op"); return nil }); err != nil {
		t.Fatal(err)
	}
	if err := SetKeep(false); err != nil || Keep() {
		t.Errorf("SetKeep(false): err=%v keep=%v", err, Keep())
	}
}

func TestAcquireBusy(t *testing.T) {
	home(t)
	dir := config.Paths().Holders
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	// A live "admin" holder: the parent process's pid is alive and not ours.
	other := os.Getppid()
	body := `{"pid":` + strconv.Itoa(other) + `,"seq":1,"purpose":"setup","mode":"admin","at":1}`
	if err := os.WriteFile(filepath.Join(dir, strconv.Itoa(other)+"-1.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := Acquire(context.Background(), AcquireOpts{Purpose: "exec", Mode: ModeText})
	if err == nil || !isBusy(err) {
		t.Fatalf("want ErrBusy, got %v", err)
	}
}

func isBusy(err error) bool { return errors.Is(err, ErrBusy) }

// An MCP server serves concurrent calls from one pid: two desktop leases of
// the same process are still two users of one keyboard focus.
func TestSameProcessDesktopLeasesConflict(t *testing.T) {
	home(t)
	first, err := Acquire(context.Background(), AcquireOpts{Purpose: "type", Mode: ModeDesktop})
	if err != nil {
		t.Fatal(err)
	}
	defer first(nil)
	_, err = Acquire(context.Background(), AcquireOpts{Purpose: "click", Mode: ModeDesktop})
	if !errors.Is(err, ErrBusy) {
		t.Fatalf("second desktop lease in one process: err = %v, want ErrBusy", err)
	}
	if len(List()) != 1 {
		t.Errorf("a refused lease must not leave its holder file: %+v", List())
	}
}

func TestSameProcessTextLeasesShare(t *testing.T) {
	home(t)
	a, err := Acquire(context.Background(), AcquireOpts{Purpose: "exec", Mode: ModeText})
	if err != nil {
		t.Fatal(err)
	}
	b, err := Acquire(context.Background(), AcquireOpts{Purpose: "exec", Mode: ModeText})
	if err != nil {
		t.Fatal(err)
	}
	if got := List(); len(got) != 2 || got[0].PID != got[1].PID || got[0].Seq == got[1].Seq {
		t.Fatalf("two leases of one pid need distinct holders: %+v", got)
	}
	_ = a(nil)
	left := List()
	if len(left) != 1 {
		t.Fatalf("releasing one lease must keep the other: %+v", left)
	}
	_ = b(nil)
	if len(List()) != 0 {
		t.Errorf("holders left: %+v", List())
	}
}

func TestReleaseOnLastRunsOnlyForTheLastLease(t *testing.T) {
	home(t)
	a, _ := Acquire(context.Background(), AcquireOpts{Purpose: "a", Mode: ModeText})
	b, _ := Acquire(context.Background(), AcquireOpts{Purpose: "b", Mode: ModeText})
	ran := 0
	_ = a(func() error { ran++; return nil })
	if ran != 0 {
		t.Fatal("onLast ran while another lease was still held")
	}
	_ = b(func() error { ran++; return nil })
	if ran != 1 {
		t.Errorf("onLast ran %d times, want once for the last lease", ran)
	}
}

// If Release cannot get the mutex it must still leave: a holder file that
// outlives its lease blocks admin work until the process dies.
func TestReleaseLeavesEvenWhenTheMutexIsUnavailable(t *testing.T) {
	home(t)
	lease, err := Acquire(context.Background(), AcquireOpts{Purpose: "exec", Mode: ModeText})
	if err != nil {
		t.Fatal(err)
	}
	before := awake.count
	oldWait := releaseWait
	releaseWait = 30 * time.Millisecond
	defer func() { releaseWait = oldWait }()
	unlock := holdFlock(t)
	defer unlock()
	if err := lease(nil); err == nil {
		t.Fatal("expected the mutex timeout to be reported")
	}
	if got := List(); len(got) != 0 {
		t.Errorf("holder file survived a failed release: %+v", got)
	}
	if awake.count != before-1 {
		t.Errorf("keep-awake count = %d, want %d (the lease must still end it)", awake.count, before-1)
	}
}

func TestKeepAwakeIsRefcountedPerProcess(t *testing.T) {
	home(t)
	base := awake.count
	a, _ := Acquire(context.Background(), AcquireOpts{Purpose: "a", Mode: ModeText})
	b, _ := Acquire(context.Background(), AcquireOpts{Purpose: "b", Mode: ModeText})
	if awake.count != base+2 {
		t.Fatalf("count = %d, want %d", awake.count, base+2)
	}
	_ = a(nil)
	_ = b(nil)
	if awake.count != base {
		t.Errorf("count = %d, want %d", awake.count, base)
	}
}
