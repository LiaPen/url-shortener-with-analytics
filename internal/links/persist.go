package links

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
)

// event is one line of the log file. Replaying every line from the top
// rebuilds the store exactly as it was.
type event struct {
	Op   string    `json:"op"` // "create", "delete" or "visit"
	ID   int64     `json:"id,omitempty"`
	Code string    `json:"code"`
	URL  string    `json:"url,omitempty"`
	At   time.Time `json:"at"`
}

// Open returns a store backed by the log file at path: it replays the file,
// if there is one, and then appends every change to it. The directory is
// created if it does not exist.
func Open(path string) (*Store, error) {
	if dir := filepath.Dir(path); dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("create data directory: %w", err)
		}
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|os.O_APPEND, 0o644)
	if err != nil {
		return nil, fmt.Errorf("open data file: %w", err)
	}
	s := NewStore()
	if err := s.replay(f); err != nil {
		f.Close()
		return nil, fmt.Errorf("replay %s: %w", path, err)
	}
	s.file = f
	return s, nil
}

// Close closes the log file. An in-memory store has nothing to close.
func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.file == nil {
		return nil
	}
	err := s.file.Close()
	s.file = nil
	return err
}

// replay applies every line of r to the empty store. A line that cannot be
// read is tolerated only if it is the last one: that is what a crash in the
// middle of a write leaves behind. A bad line anywhere else means the file
// is damaged, and starting with half the data would hide that, so it fails.
func (s *Store) replay(r io.Reader) error {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	var pending error // error on the previous line, forgiven if it was the last
	line := 0
	for sc.Scan() {
		line++
		if pending != nil {
			return pending
		}
		var e event
		if err := json.Unmarshal(sc.Bytes(), &e); err != nil {
			pending = fmt.Errorf("line %d: %w", line, err)
			continue
		}
		if err := s.apply(e); err != nil {
			return fmt.Errorf("line %d: %w", line, err)
		}
	}
	return sc.Err()
}

// apply changes the in-memory state for one event. It is used for replay;
// the live methods change the state themselves after writing the event.
func (s *Store) apply(e event) error {
	switch e.Op {
	case "create":
		s.byCode[e.Code] = &Link{ID: e.ID, Code: e.Code, URL: e.URL, CreatedAt: e.At}
		if e.ID >= s.nextID {
			s.nextID = e.ID + 1
		}
	case "delete":
		delete(s.byCode, e.Code)
	case "visit":
		if l, ok := s.byCode[e.Code]; ok {
			at := e.At
			l.Visits++
			l.LastVisitAt = &at
		}
	default:
		return errors.New("unknown op " + e.Op)
	}
	return nil
}

// appendLocked writes one event to the log before the caller changes memory,
// so the file is never behind what a client has been told. No fsync: the line
// reaches the operating system, which survives the process dying but not a
// power cut. Caller holds s.mu.
func (s *Store) appendLocked(e event) error {
	if s.file == nil {
		return nil
	}
	b, err := json.Marshal(e)
	if err != nil {
		return err
	}
	_, err = s.file.Write(append(b, '\n'))
	return err
}

// truncateLocked empties the log, for Reset. Caller holds s.mu.
func (s *Store) truncateLocked() error {
	if s.file == nil {
		return nil
	}
	return s.file.Truncate(0)
}
