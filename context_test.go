package alilog

import (
	"context"
	"fmt"
	"reflect"
	"sync"
	"testing"
)

func TestWithContextIsolatesParentAndSiblings(t *testing.T) {
	parent := WithTraceId("request=1").With("request", "original")
	ctx := parent.CreateLogContext(context.Background())
	first := WithContext(ctx)
	second := WithContext(ctx)
	first.WithTraceId("sourceId=1")
	second.WithTraceId("sourceId=2")
	first.params.Params["request"] = "first"

	assertTraceIDs(t, parent.params, "request=1")
	contextParams, _ := getLogParamsFromContext(ctx)
	assertTraceIDs(t, contextParams, "request=1")
	assertTraceIDs(t, first.params, "request=1", "sourceId=1")
	assertTraceIDs(t, second.params, "request=1", "sourceId=2")
	if got := second.params.Params["request"]; got != "original" {
		t.Fatalf("sibling inherited modified field: %v", got)
	}
	if got := contextParams.Params["request"]; got != "original" {
		t.Fatalf("context field was modified: %v", got)
	}
}

func TestCreateLogContextCapturesSnapshot(t *testing.T) {
	logger := WithTraceId("request=1").With("request", "original")
	ctx := logger.CreateLogContext(context.Background())
	// Existing callers intentionally ignore WithTraceId's return value.
	if got := logger.WithTraceId("sourceId=1"); got != logger {
		t.Fatal("WithTraceId must continue to modify and return its receiver")
	}
	logger.params.Params["request"] = "changed"

	assertTraceIDs(t, logger.params, "request=1", "sourceId=1")
	snapshot := WithContext(ctx)
	assertTraceIDs(t, snapshot.params, "request=1")
	if got := snapshot.params.Params["request"]; got != "original" {
		t.Fatalf("context did not snapshot fields: %v", got)
	}
}

func TestAppendTraceIdToContextIsolatesBranches(t *testing.T) {
	parent := WithTraceId("request=1").With("request", "original").CreateLogContext(context.Background())
	first := AppendTraceIdToContext(parent, "sourceId=1")
	second := AppendTraceIdToContext(parent, "sourceId=2")
	firstParams, _ := getLogParamsFromContext(first)
	firstParams.Params["request"] = "first"

	assertTraceIDs(t, WithContext(parent).params, "request=1")
	assertTraceIDs(t, WithContext(first).params, "request=1", "sourceId=1")
	assertTraceIDs(t, WithContext(second).params, "request=1", "sourceId=2")
	if got := WithContext(second).params.Params["request"]; got != "original" {
		t.Fatalf("sibling context inherited modified fields: %v", got)
	}
	if got := WithContext(parent).params.Params["request"]; got != "original" {
		t.Fatalf("parent context inherited modified fields: %v", got)
	}
	assertTraceIDs(t, WithContext(AppendTraceIdToContext(context.Background(), "root")).params, "root")
}

func TestWithPreservesTraceAndIsolatesFields(t *testing.T) {
	parent := WithTraceId("request=1").With("request", "original")
	child := parent.With("source", 42).With("request", "child")
	assertTraceIDs(t, child.params, "request=1")
	child.WithTraceId("sourceId=42")
	assertTraceIDs(t, parent.params, "request=1")
	assertTraceIDs(t, child.params, "request=1", "sourceId=42")
	if got := parent.params.Params["request"]; got != "original" {
		t.Fatalf("child overwrote parent field: %v", got)
	}
	if got := child.params.Params["source"]; got != 42 {
		t.Fatalf("derived logger lost field: %v", got)
	}
}

func TestConcurrentContextDerivation(t *testing.T) {
	// Contexts with no Params map must remain safe for concurrent readers.
	ctx := writeToContext(context.Background(), &LogParams{TraceId: []string{"request=1"}})
	parentParams, _ := getLogParamsFromContext(ctx)
	var workers sync.WaitGroup
	for worker := 0; worker < 8; worker++ {
		workers.Add(1)
		go func(worker int) {
			defer workers.Done()
			for iteration := 0; iteration < 20; iteration++ {
				id := fmt.Sprintf("worker=%d,item=%d", worker, iteration)
				logger := WithContext(ctx)
				logger.WithTraceId(id)
				assertTraceIDs(t, logger.params, "request=1", id)
				derived := AppendTraceIdToContext(ctx, id)
				assertTraceIDs(t, WithContext(derived).params, "request=1", id)
				parentParams.getStrValue("missing")
			}
		}(worker)
	}
	workers.Wait()
	assertTraceIDs(t, parentParams, "request=1")
	if parentParams.Params != nil {
		t.Fatal("reading context fields initialized the shared Params map")
	}
}

func assertTraceIDs(t *testing.T, params *LogParams, expected ...string) {
	t.Helper()
	if params == nil {
		t.Fatal("missing log params")
	}
	if !reflect.DeepEqual(params.TraceId, expected) {
		t.Fatalf("trace IDs = %v, want %v", params.TraceId, expected)
	}
}
