package app

import (
	"context"
	"crypto/rand"
	"errors"
	"io/fs"
	"slices"
	"sync"
	"time"

	"bqshell/internal/files"
)

type transfer struct {
	From        string        `json:"from"`
	To          string        `json:"to"`
	Source      string        `json:"source"`
	Destination string        `json:"destination"`
	Options     files.Options `json:"options"`
}

type jobState struct {
	transfer
	ID       string         `json:"id"`
	State    string         `json:"state"`
	Error    string         `json:"error"`
	Conflict bool           `json:"conflict"`
	Progress files.Progress `json:"progress"`
	Started  int64          `json:"started"`
	Ended    int64          `json:"ended"`
}

type job struct {
	jobState
	resume chan struct{}
	cancel context.CancelFunc
}

type queue struct {
	mu     sync.Mutex
	ctx    context.Context
	cancel context.CancelFunc
	jobs   []*job
	slots  chan struct{}
	wg     sync.WaitGroup
}

func newQueue() *queue {
	ctx, cancel := context.WithCancel(context.Background())
	return &queue{ctx: ctx, cancel: cancel, slots: make(chan struct{}, 3)}
}

func (q *queue) close() {
	q.mu.Lock()
	q.cancel()
	q.mu.Unlock()
	q.wg.Wait()
}

func (q *queue) list() []jobState {
	q.mu.Lock()
	defer q.mu.Unlock()
	rows := make([]jobState, 0, len(q.jobs))
	for _, j := range q.jobs {
		rows = append(rows, j.jobState)
	}
	slices.Reverse(rows)
	return rows
}

func (q *queue) control(id, op string) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if op == "clear" {
		q.jobs = slices.DeleteFunc(q.jobs, func(j *job) bool { return j.Ended > 0 && (id == "" || id == j.ID) })
		return nil
	}
	for _, j := range q.jobs {
		if j.ID != id || j.Ended != 0 {
			continue
		}
		switch op {
		case "pause":
			if j.resume == nil {
				j.resume = make(chan struct{})
				j.State = "paused"
			}
		case "resume":
			if j.resume != nil {
				close(j.resume)
				j.resume = nil
				j.State = "active"
				if j.Started == 0 {
					j.State = "waiting"
				}
			}
		case "cancel":
			j.cancel()
		default:
			return errors.New("不支持的传输操作")
		}
		return nil
	}
	return errors.New("任务已结束")
}

func (e *Engine) enqueue(t transfer) (string, error) {
	if t.Options.Packed {
		id := t.Source
		if id == "local" {
			id = t.Destination
		} else if t.Destination != "local" {
			return "", errors.New("打包传输仅支持本机与 SSH 之间的传输")
		}
		s, err := e.get(id)
		if err != nil || s.protocol != "ssh" || s.mon == nil {
			return "", errors.New("打包传输需要启用 SSH Exec Channel")
		}
	}
	src, srcCtx, err := e.fileSystem(t.Source)
	if err != nil {
		return "", err
	}
	dst, dstCtx, err := e.fileSystem(t.Destination)
	if err != nil {
		return "", err
	}
	q := e.transfers
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.ctx.Err() != nil {
		return "", q.ctx.Err()
	}
	for _, j := range q.jobs {
		if j.Ended == 0 && j.Destination == t.Destination && j.To == t.To {
			return "", errors.New("同一目标已有传输任务")
		}
	}
	ctx, cancel := context.WithCancel(q.ctx)
	j := &job{jobState: jobState{ID: rand.Text(), transfer: t, State: "waiting"}, cancel: cancel}
	q.jobs = append(q.jobs, j)
	stopSrc := context.AfterFunc(srcCtx, cancel)
	stopDst := context.AfterFunc(dstCtx, cancel)
	q.wg.Go(func() {
		defer cancel()
		defer stopSrc()
		defer stopDst()
		wait := func(ctx context.Context) error {
			for {
				q.mu.Lock()
				c := j.resume
				q.mu.Unlock()
				if c == nil {
					return ctx.Err()
				}
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-c:
				}
			}
		}
		run := func() error {
			if err := wait(ctx); err != nil {
				return err
			}
			select {
			case q.slots <- struct{}{}:
				defer func() { <-q.slots }()
			case <-ctx.Done():
				return ctx.Err()
			}
			q.mu.Lock()
			j.Started = time.Now().UnixMilli()
			if j.resume == nil {
				j.State = "active"
			}
			q.mu.Unlock()
			opts := t.Options
			opts.Wait = wait
			return files.Copy(ctx, src, t.From, dst, t.To, opts, func(p files.Progress) {
				q.mu.Lock()
				j.Progress = p
				q.mu.Unlock()
			})
		}
		result := run()
		q.mu.Lock()
		defer q.mu.Unlock()
		j.Ended = time.Now().UnixMilli()
		switch {
		case result == nil:
			j.State = "done"
		case errors.Is(result, context.Canceled) || ctx.Err() != nil:
			j.State = "canceled"
		default:
			j.State = "error"
			j.Error = result.Error()
			j.Conflict = errors.Is(result, fs.ErrExist)
		}
	})
	return j.ID, nil
}
