package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"
)

type Status string

const (
	Queued      Status = "queued"
	Downloading Status = "downloading"
	Processing  Status = "processing"
	Completed   Status = "completed"
	Failed      Status = "failed"
	Canceled    Status = "canceled"
)

var (
	errShutdown = errors.New("shutdown")
	errCanceled = errors.New("canceled")
	errNotFound = errors.New("Download nicht gefunden")
	errState    = errors.New("Aktion im aktuellen Status nicht möglich")
)

type Job struct {
	ID         string     `json:"id"`
	URL        string     `json:"url"`
	Title      string     `json:"title"`
	Thumbnail  string     `json:"thumbnail"`
	Uploader   string     `json:"uploader"`
	Duration   float64    `json:"duration"`
	Format     string     `json:"format"`
	Quality    string     `json:"quality"`
	Status     Status     `json:"status"`
	Progress   float64    `json:"progress"`
	Speed      float64    `json:"speed"`
	ETA        int        `json:"eta"`
	Filename   string     `json:"filename,omitempty"`
	Size       int64      `json:"size,omitempty"`
	Error      string     `json:"error,omitempty"`
	CreatedAt  time.Time  `json:"createdAt"`
	FinishedAt *time.Time `json:"finishedAt,omitempty"`
}

func (j *Job) active() bool { return j.Status == Downloading || j.Status == Processing }

type Downloader interface {
	Download(ctx context.Context, id, url, format, quality string, emit func(Event)) error
}

// Manager owns the queue. Every field below mu is guarded by it.
type Manager struct {
	dl        Downloader
	dir       string
	stateFile string
	max       int
	ctx       context.Context
	stop      context.CancelCauseFunc
	wg        sync.WaitGroup

	mu      sync.Mutex
	jobs    []*Job // oldest first
	running map[string]context.CancelCauseFunc
	subs    map[chan struct{}]struct{}
}

func NewManager(dl Downloader, downloadDir, stateFile string, maxConcurrent int) (*Manager, error) {
	ctx, stop := context.WithCancelCause(context.Background())
	m := &Manager{
		dl: dl, dir: downloadDir, stateFile: stateFile, max: maxConcurrent, ctx: ctx, stop: stop,
		running: map[string]context.CancelCauseFunc{}, subs: map[chan struct{}]struct{}{},
	}
	data, err := os.ReadFile(stateFile)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if err == nil {
		if err := json.Unmarshal(data, &m.jobs); err != nil {
			return nil, fmt.Errorf("parse %s: %w", stateFile, err)
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, j := range m.jobs {
		if j.active() { // interrupted by a crash
			j.Status = Queued
		}
	}
	m.dispatch()
	return m, nil
}

// Close stops running downloads and leaves them queued for the next start.
func (m *Manager) Close() {
	m.stop(errShutdown)
	m.wg.Wait()
	m.mu.Lock()
	defer m.mu.Unlock()
	m.save()
}

func (m *Manager) List() []Job {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Job, 0, len(m.jobs))
	for _, j := range slices.Backward(m.jobs) {
		out = append(out, *j)
	}
	return out
}

func (m *Manager) Get(id string) (Job, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if j := m.find(id); j != nil {
		return *j, nil
	}
	return Job{}, errNotFound
}

// Add queues jobs and skips those that are already queued or running.
func (m *Manager) Add(jobs []Job) (added int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, n := range jobs {
		if slices.ContainsFunc(m.jobs, func(j *Job) bool {
			return j.URL == n.URL && j.Format == n.Format && j.Quality == n.Quality && (j.Status == Queued || j.active())
		}) {
			continue
		}
		n.ID, n.Status, n.CreatedAt = rand.Text(), Queued, time.Now()
		m.jobs = append(m.jobs, &n)
		added++
	}
	m.changed()
	return added
}

func (m *Manager) Cancel(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	j := m.find(id)
	switch {
	case j == nil:
		return errNotFound
	case j.active():
		m.running[id](errCanceled) // run() records the new status
	case j.Status == Queued:
		j.Status = Canceled
		m.changed()
	default:
		return errState
	}
	return nil
}

func (m *Manager) Retry(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	j := m.find(id)
	if j == nil {
		return errNotFound
	}
	if j.Status != Failed && j.Status != Canceled {
		return errState
	}
	j.Status, j.Error, j.Progress, j.FinishedAt = Queued, "", 0, nil
	m.changed()
	return nil
}

// Delete removes a job. deleteFile also removes its file unless another job uses it.
func (m *Manager) Delete(id string, deleteFile bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	j := m.find(id)
	if j == nil {
		return errNotFound
	}
	if j.active() {
		return errState
	}
	if deleteFile && j.Filename != "" && !slices.ContainsFunc(m.jobs, func(o *Job) bool { return o != j && o.Filename == j.Filename }) {
		if err := os.Remove(filepath.Join(m.dir, filepath.Base(j.Filename))); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	m.jobs = slices.DeleteFunc(m.jobs, func(o *Job) bool { return o == j })
	m.changed()
	return nil
}

// Subscribe returns a channel that signals "something changed". Signals are
// coalesced, so a slow reader never misses the latest state.
func (m *Manager) Subscribe() (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.subs[ch] = struct{}{}
	return ch, func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		delete(m.subs, ch)
	}
}

func (m *Manager) find(id string) *Job {
	if i := slices.IndexFunc(m.jobs, func(j *Job) bool { return j.ID == id }); i >= 0 {
		return m.jobs[i]
	}
	return nil
}

func (m *Manager) notify() {
	for ch := range m.subs {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

func (m *Manager) changed() {
	m.dispatch()
	m.save()
	m.notify()
}

func (m *Manager) dispatch() {
	for _, j := range m.jobs {
		if len(m.running) >= m.max || m.ctx.Err() != nil {
			return
		}
		if j.Status != Queued {
			continue
		}
		ctx, cancel := context.WithCancelCause(m.ctx)
		m.running[j.ID] = cancel
		j.Status, j.Progress, j.Speed, j.ETA = Downloading, 0, 0, 0
		m.wg.Go(func() { m.run(ctx, j) })
	}
}

// run relies on active jobs never being deleted, so j stays in m.jobs.
func (m *Manager) run(ctx context.Context, j *Job) {
	err := m.dl.Download(ctx, j.ID, j.URL, j.Format, j.Quality, func(e Event) {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.apply(j, e)
		m.notify()
	})

	m.mu.Lock()
	defer m.mu.Unlock()
	m.running[j.ID](nil)
	delete(m.running, j.ID)
	j.Speed, j.ETA = 0, 0
	now := time.Now()
	switch {
	case err == nil:
		j.Status, j.Progress, j.FinishedAt = Completed, 100, &now
	case errors.Is(err, errShutdown):
		j.Status = Queued
	case errors.Is(err, errCanceled):
		j.Status = Canceled
	default:
		j.Status, j.Error, j.FinishedAt = Failed, err.Error(), &now
		slog.Warn("download failed", "id", j.ID, "url", j.URL, "error", err)
	}
	m.changed()
}

func (m *Manager) apply(j *Job, e Event) {
	switch e.Kind {
	case "meta":
		j.Title, j.Thumbnail, j.Uploader, j.Duration = e.Title, e.Thumbnail, e.Uploader, e.Duration
	case "progress":
		j.Status, j.Progress, j.Speed, j.ETA = Downloading, max(j.Progress, e.Progress), e.Speed, e.ETA
	case "processing":
		j.Status, j.Speed, j.ETA = Processing, 0, 0
	case "file":
		j.Filename = filepath.Base(e.File)
		if st, err := os.Stat(filepath.Join(m.dir, j.Filename)); err == nil {
			j.Size = st.Size()
		}
	}
}

// save writes atomically so a crash cannot leave a truncated state file.
func (m *Manager) save() {
	data, err := json.MarshalIndent(m.jobs, "", "  ")
	if err == nil {
		tmp := m.stateFile + ".tmp"
		if err = os.WriteFile(tmp, data, 0o600); err == nil {
			err = os.Rename(tmp, m.stateFile)
		}
	}
	if err != nil {
		slog.Error("save state", "error", err)
	}
}
