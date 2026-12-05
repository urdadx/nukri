package ui

import (
	"io/fs"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/urdadx/nukri/internal/fs/walk"
)

const searchBatchSize = 512

// searchCandidateLimit caps how many entries one scan collects, so searching
// from / or a huge home directory can't exhaust memory.
const searchCandidateLimit = 200_000

// searchCandidate is one scanned entry. Its full path is the search root joined
// with relative; it isn't stored, to keep large scans small.
type searchCandidate struct {
	name, nameKey, relative, relativeKey string
	directory                            bool
}

type searchEvent struct {
	token      uint64
	candidates []searchCandidate
	scanned    int
	done       bool
	truncated  bool // the scan stopped at the candidate limit
	err        error
}

type searchRequest struct {
	token uint64
	root  string
}

type searchJob struct {
	request searchRequest
	results chan searchEvent
	cancel  atomic.Bool
	stopped chan struct{}
	stop    sync.Once
}

// SearchPool owns one filesystem worker. New requests replace pending work and
// cancel the active traversal so recursive scans never compete for disk I/O.
type SearchPool struct {
	mu      sync.Mutex
	ready   *sync.Cond
	pending *searchJob
	active  *searchJob
}

func NewSearchPool() *SearchPool {
	p := &SearchPool{}
	p.ready = sync.NewCond(&p.mu)
	go p.worker()
	return p
}

func (p *SearchPool) Submit(request searchRequest) <-chan searchEvent {
	job := &searchJob{request: request, results: make(chan searchEvent, 8), stopped: make(chan struct{})}
	p.mu.Lock()
	if p.pending != nil {
		p.pending.cancelJob()
		close(p.pending.results)
	}
	if p.active != nil {
		p.active.cancelJob()
	}
	p.pending = job
	p.ready.Signal()
	p.mu.Unlock()
	return job.results
}

func (p *SearchPool) Cancel() {
	p.mu.Lock()
	if p.pending != nil {
		p.pending.cancelJob()
		close(p.pending.results)
		p.pending = nil
	}
	if p.active != nil {
		p.active.cancelJob()
	}
	p.mu.Unlock()
}

func (p *SearchPool) worker() {
	for {
		p.mu.Lock()
		for p.pending == nil {
			p.ready.Wait()
		}
		job := p.pending
		p.pending = nil
		p.active = job
		p.mu.Unlock()

		p.scan(job)
		close(job.results)

		p.mu.Lock()
		if p.active == job {
			p.active = nil
		}
		p.mu.Unlock()
	}
}

func (p *SearchPool) scan(job *searchJob) {
	batch := make([]searchCandidate, 0, searchBatchSize)
	scanned := 0
	stopped, truncated := false, false
	err := walk.Tree(job.request.root, func(path string, entry fs.DirEntry) error {
		if job.cancel.Load() {
			stopped = true
			return fs.SkipAll
		}
		if scanned >= searchCandidateLimit {
			truncated = true
			return fs.SkipAll
		}
		scanned++
		relative, err := filepath.Rel(job.request.root, path)
		if err != nil {
			return fs.SkipDir
		}
		batch = append(batch, searchCandidate{
			name: entry.Name(), nameKey: strings.ToLower(entry.Name()),
			relative: relative, relativeKey: strings.ToLower(relative), directory: entry.IsDir(),
		})
		if len(batch) == searchBatchSize {
			if !job.send(searchEvent{token: job.request.token, candidates: batch, scanned: scanned}) {
				stopped = true
				return fs.SkipAll
			}
			batch = make([]searchCandidate, 0, searchBatchSize)
		}
		return nil
	})
	if stopped {
		return
	}
	if err != nil {
		job.send(searchEvent{token: job.request.token, scanned: scanned, done: true, err: err})
		return
	}
	job.send(searchEvent{token: job.request.token, candidates: batch, scanned: scanned, done: true, truncated: truncated})
}

func (j *searchJob) send(event searchEvent) bool {
	if j.cancel.Load() {
		return false
	}
	select {
	case j.results <- event:
		return !j.cancel.Load()
	case <-j.stopped:
		return false
	}
}

func (j *searchJob) cancelJob() {
	j.cancel.Store(true)
	j.stop.Do(func() { close(j.stopped) })
}
