package ingest

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"sync"
	"time"

	"github.com/linhn0617/clio/internal/config"
	"github.com/linhn0617/clio/internal/lock"
)

// agy's transcripts carry no project path; it lives in the summaries database agy
// keeps writing. clio never opens agy's files through SQLite: that can create -wal
// and -shm files beside them or hold up agy's checkpoints. It copies them with plain
// reads into its own data directory and queries the copy (design §6).

const (
	agySummariesName = "conversation_summaries.db"
	agyCopyPrefix    = "agy-summaries-"
	agySummariesMax  = 64 << 20 // the database and its -wal together
)

var (
	// agyCopyMu guards creating and sweeping copy directories; agyLiveCopies holds
	// the ones passes of this process are using.
	agyCopyMu     sync.Mutex
	agyLiveCopies = map[string]bool{}
)

type agySummary struct {
	title, projectPath string
}

// agySummaries is the summaries database as seen by one ingest pass: copied at most
// once, on the first lookup, and removed by close. find tells a missing row, or no
// database at all, from a database that is there and cannot be read.
type agySummaries struct {
	src       string // agy's database; "" when the source has no root
	log       *slog.Logger
	afterCopy func() // test hook, run between copying and the second stat

	mu      sync.Mutex
	swept   bool
	tried   bool
	absent  bool // there is no database file
	dir     string
	db      *sql.DB
	copied  agyFiles // the source files' state the copy was made from
	release func()   // releases the copy's lock
}

// newAgySummaries starts a pass over the database beside the brain root. It does not
// touch the disk until the pass needs it.
func newAgySummaries(root string, log *slog.Logger) *agySummaries {
	s := &agySummaries{log: log}
	if root != "" {
		s.src = filepath.Join(filepath.Dir(root), agySummariesName)
	}
	return s
}

// sweep removes copies left behind by runs that did not finish, once per pass.
func (s *agySummaries) sweep() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sweepLocked()
}

func (s *agySummaries) sweepLocked() {
	if s.swept || s.src == "" {
		return
	}
	s.swept = true
	data, err := config.DataDir()
	if err != nil {
		return
	}
	sweepAgyCopiesIn(data, s.log)
}

// agyCopyDirName is what MkdirTemp makes of a copy's prefix and pid.
var agyCopyDirName = regexp.MustCompile(`^` + agyCopyPrefix + `([0-9]+)-[0-9]+$`)

const (
	// agyLockName is the file in a copy directory that its owner keeps locked.
	agyLockName = "lock"
	// agyCopyMaxAge is far longer than any pass. It clears a copy whose lock cannot
	// be asked (none was made, or the platform has none) and whose pid is in use.
	agyCopyMaxAge = 24 * time.Hour
)

// sweepAgyCopiesIn removes the copy directories in data that no running pass owns.
// Only directories named like a copy, directly inside an absolute data, are removed.
func sweepAgyCopiesIn(data string, log *slog.Logger) {
	if !filepath.IsAbs(data) {
		return
	}
	entries, err := os.ReadDir(data)
	if err != nil {
		return
	}
	agyCopyMu.Lock()
	defer agyCopyMu.Unlock()
	for _, e := range entries {
		m := agyCopyDirName.FindStringSubmatch(e.Name())
		if m == nil || !e.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(m[1])
		if err != nil {
			continue
		}
		dir := filepath.Join(data, e.Name())
		if agyLiveCopies[dir] || !agyCopyAbandoned(dir, pid) {
			continue
		}
		if err := os.RemoveAll(dir); err != nil {
			log.Warn("remove leftover antigravity summaries copy", "dir", dir, "err", err)
		}
	}
}

// agyCopyAbandoned reports whether the run that made dir has let it go. The lock
// answers that when there is one; a pid may have been given to another program.
func agyCopyAbandoned(dir string, pid int) bool {
	switch lock.ProbeHold(filepath.Join(dir, agyLockName)) {
	case lock.HoldTaken:
		return false
	case lock.HoldFree:
		return true
	}
	if pid == os.Getpid() || !lock.PidAlive(pid) {
		return true
	}
	fi, err := os.Stat(dir)
	return err == nil && time.Since(fi.ModTime()) > agyCopyMaxAge
}

// errAgyNoRow and errAgyUnavailable separate "the database has no row for the
// conversation" from "the database could not be asked".
var (
	errAgyNoRow       = errors.New("no summary row")
	errAgyUnavailable = errors.New("summaries database unavailable")
)

// lookup returns the conversation's row, if the database can be read and has one.
func (s *agySummaries) lookup(id string) (agySummary, bool) {
	row, err := s.find(id)
	return row, err == nil
}

// find returns the conversation's row, errAgyNoRow or errAgyUnavailable.
func (s *agySummaries) find(id string) (agySummary, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.tried {
		s.tried = true
		if s.src != "" {
			s.sweepLocked()
			if err := s.open(); err != nil {
				s.log.Debug("antigravity summaries unavailable", "path", s.src, "err", err)
				s.remove()
				_, serr := os.Stat(s.src)
				s.absent = errors.Is(serr, fs.ErrNotExist)
			}
		}
	}
	if s.db == nil {
		if s.absent {
			return agySummary{}, errAgyNoRow
		}
		return agySummary{}, errAgyUnavailable
	}
	var got string
	var title, uris sql.NullString
	err := s.db.QueryRow(`SELECT conversation_id, title, workspace_uris
		FROM conversation_summaries WHERE conversation_id = ?`, id).Scan(&got, &title, &uris)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return agySummary{}, errAgyNoRow
		}
		s.log.Debug("antigravity summaries query failed", "path", s.src, "err", err)
		return agySummary{}, errAgyUnavailable
	}
	if got != id {
		return agySummary{}, errAgyUnavailable
	}
	return agySummary{title: title.String, projectPath: agyProjectPath(uris.String)}, nil
}

// close ends the pass and removes the copy.
func (s *agySummaries) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.remove()
}

func (s *agySummaries) remove() {
	if s.db != nil {
		s.db.Close()
		s.db = nil
	}
	if s.dir == "" {
		return
	}
	if err := os.RemoveAll(s.dir); err != nil {
		s.log.Warn("remove antigravity summaries copy", "dir", s.dir, "err", err)
	}
	agyCopyMu.Lock()
	delete(agyLiveCopies, s.dir)
	agyCopyMu.Unlock()
	s.dir = ""
	if s.release != nil {
		s.release() // after the removal, so no other run sees the directory unlocked
		s.release = nil
	}
}

var errAgyChanged = errors.New("summaries database changed while it was copied")

// open copies the database and its -wal and opens the copy.
func (s *agySummaries) open() error {
	before, err := statAgySummaries(s.src)
	if err != nil {
		return err
	}
	data, err := config.DataDir()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(data, 0o700); err != nil {
		return err
	}
	agyCopyMu.Lock()
	s.dir, err = os.MkdirTemp(data, agyCopyPrefix+strconv.Itoa(os.Getpid())+"-*") // 0700
	if err == nil {
		agyLiveCopies[s.dir] = true
	}
	agyCopyMu.Unlock()
	if err != nil {
		return err
	}
	if s.release, err = lock.Hold(filepath.Join(s.dir, agyLockName)); err != nil {
		s.log.Debug("antigravity summaries copy is not locked", "dir", s.dir, "err", err)
	}
	dst := filepath.Join(s.dir, agySummariesName)
	for attempt := 0; ; attempt++ {
		err := s.copyOnce(dst, before)
		after, statErr := statAgySummaries(s.src)
		if statErr != nil {
			return statErr
		}
		if after == before {
			if err != nil {
				return err
			}
			s.copied = after
			break
		}
		if attempt == 1 {
			return errAgyChanged
		}
		before = after
	}
	db, err := sql.Open("sqlite", dst)
	if err != nil {
		return err
	}
	db.SetMaxOpenConns(1)
	s.db = db
	return nil
}

func (s *agySummaries) copyOnce(dst string, st agyFiles) error {
	for _, suffix := range []string{"", "-wal"} {
		if err := os.Remove(dst + suffix); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	if err := copyReadOnly(s.src, dst, st.db.size); err != nil {
		return err
	}
	if st.wal.present {
		if err := copyReadOnly(s.src+"-wal", dst+"-wal", st.wal.size); err != nil {
			return err
		}
	}
	if s.afterCopy != nil {
		s.afterCopy()
	}
	return nil
}

// copyReadOnly copies the first size bytes of src, opened for reading only.
func copyReadOnly(src, dst string, size int64) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, io.LimitReader(in, size))
	return errors.Join(err, out.Close())
}

type agyFileState struct {
	present     bool
	size, mtime int64
}

type agyFiles struct{ db, wal agyFileState }

// statAgySummaries fails when there is no database, or the two files are not regular
// files or are too large to copy.
func statAgySummaries(path string) (agyFiles, error) {
	stat := func(p string) (agyFileState, error) {
		fi, err := os.Stat(p)
		if err != nil {
			return agyFileState{}, err
		}
		if !fi.Mode().IsRegular() {
			return agyFileState{}, fmt.Errorf("%s is not a regular file", p)
		}
		return agyFileState{present: true, size: fi.Size(), mtime: fi.ModTime().UnixNano()}, nil
	}
	var st agyFiles
	var err error
	if st.db, err = stat(path); err != nil {
		return st, err
	}
	if st.wal, err = stat(path + "-wal"); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return st, err
	}
	if st.db.size+st.wal.size > agySummariesMax {
		return st, fmt.Errorf("summaries database is larger than %d bytes", agySummariesMax)
	}
	return st, nil
}

// agyProjectPath returns the first file:// entry of a workspace_uris JSON array that
// decodes to an absolute path on this platform, or "".
func agyProjectPath(workspaceURIs string) string {
	var uris []string
	if json.Unmarshal([]byte(workspaceURIs), &uris) != nil {
		return ""
	}
	for _, raw := range uris {
		u, err := url.Parse(raw)
		if err != nil || u.Scheme != "file" || (u.Host != "" && u.Host != "localhost") {
			continue
		}
		if p := filepath.FromSlash(u.Path); filepath.IsAbs(p) {
			return p
		}
	}
	return ""
}
