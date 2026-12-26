//go:build unix

package ingest

import (
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"
)

// Liveness comes from the lock a copy's owner holds, not from the pid in the name,
// which another program may have been given since.
func TestAntigravitySweepUsesTheCopyLock(t *testing.T) {
	data := agyDataDir(t)
	other := strconv.Itoa(os.Getppid()) // a running process that is not clio
	mk := func(name string) string {
		dir := filepath.Join(data, name)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	lockIn := func(dir string) *os.File {
		f, err := os.OpenFile(filepath.Join(dir, "lock"), os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { f.Close() })
		return f
	}
	reused := mk(agyCopyPrefix + other + "-1")
	lockIn(reused).Close()
	held := mk(agyCopyPrefix + strconv.Itoa(agyDead) + "-2")
	if err := syscall.Flock(int(lockIn(held).Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	old := mk(agyCopyPrefix + other + "-3") // no lock, far older than any pass
	past := time.Now().Add(-48 * time.Hour)
	if err := os.Chtimes(old, past, past); err != nil {
		t.Fatal(err)
	}
	young := mk(agyCopyPrefix + other + "-4")
	notACopy := mk(agyCopyPrefix + strconv.Itoa(agyDead) + "-notes")

	root := filepath.Join(t.TempDir(), "brain")
	agySummariesFor(t, root, "a", "t", "[]")
	s := newAgySummaries(root, agyQuiet)
	defer s.close()
	if _, ok := s.lookup("a"); !ok {
		t.Fatal("lookup failed")
	}
	// A running pass holds its copy's lock.
	f, err := os.OpenFile(filepath.Join(s.dir, "lock"), os.O_RDWR, 0o600)
	if err != nil {
		t.Errorf("the live copy has no lock file: %v", err)
	} else {
		defer f.Close()
		if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err == nil {
			t.Error("the live copy's lock is not held")
		}
	}

	for dir, want := range map[string]bool{reused: false, held: true, old: false, young: true, notACopy: true} {
		if _, err := os.Stat(dir); (err == nil) != want {
			t.Errorf("%s exists = %v, want %v", filepath.Base(dir), err == nil, want)
		}
	}
}
