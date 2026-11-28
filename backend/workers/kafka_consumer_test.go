package workers

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/segmentio/kafka-go"
)

var errBrokerUnreachable = errors.New("failed to dial: dial tcp :0: connect: connection refused")

type scriptedReader struct {
	steps     []error
	cancel    context.CancelFunc
	fetches   int
	committed []int64
}

func (r *scriptedReader) FetchMessage(ctx context.Context) (kafka.Message, error) {
	if r.fetches == len(r.steps) {
		r.cancel()
		<-ctx.Done()
		return kafka.Message{}, ctx.Err()
	}
	step := r.steps[r.fetches]
	r.fetches++
	if step != nil {
		return kafka.Message{}, step
	}
	return kafka.Message{Offset: int64(r.fetches)}, nil
}

func (r *scriptedReader) CommitMessages(_ context.Context, msgs ...kafka.Message) error {
	for _, m := range msgs {
		r.committed = append(r.committed, m.Offset)
	}
	return nil
}

// A broker hiccup must not end consumption: on 2026-11-22 one dial error stopped
// every consumer for five days while the worker process looked healthy.
func TestConsumeLoopSurvivesFetchErrors(t *testing.T) {
	prev := fetchRetryDelay
	fetchRetryDelay = time.Millisecond
	t.Cleanup(func() { fetchRetryDelay = prev })

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r := &scriptedReader{steps: []error{nil, errBrokerUnreachable, errBrokerUnreachable, nil}, cancel: cancel}

	var handled []int64
	done := make(chan struct{})
	go func() {
		consumeLoop(ctx, r, "topic-agent-metrics", func(m kafka.Message) { handled = append(handled, m.Offset) })
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("consumeLoop did not return after context cancel")
	}

	if len(handled) != 2 || handled[0] != 1 || handled[1] != 4 {
		t.Fatalf("messages after the errors must still be handled, got %v", handled)
	}
	if len(r.committed) != 2 {
		t.Fatalf("each handled message must be committed, got %v", r.committed)
	}
}
