package alilog

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aliyun/aliyun-log-go-sdk/producer"
)

func TestFullBufferDoesNotBlockByDefault(t *testing.T) {
	resetTestSlsConfig(t)
	release := make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		<-release
		w.Header().Set("x-log-requestid", "test-request")
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(server.Close)
	t.Cleanup(func() {
		unblock()
		CloseSlsLog(5000)
	})
	config := testSlsConfig("test-project", "test-store")
	config.EndPoint = server.URL
	SetConfig(config)
	StartSlsLog()

	// Hold all HTTP responses so queued bytes cannot be released. These logs
	// exceed the configured buffer without printing large payloads locally.
	filled := make(chan struct{})
	go func() {
		for i := 0; i < 10; i++ {
			writeLogToSls("127.0.0.1", "", &logDto{
				ProjectName: "test-project", LogStoreName: "test-store", Time: time.Now(),
				Contents: map[string]string{"message": strings.Repeat("x", 1024*1024)},
			})
		}
		close(filled)
	}()
	select {
	case <-filled:
	case <-time.After(3 * time.Second):
		unblock()
		<-filled
		t.Fatal("filling the buffer blocked on SLS")
	}

	var output bytes.Buffer
	previous := stdError.Writer()
	stdError.SetOutput(&output)
	t.Cleanup(func() { stdError.SetOutput(previous) })
	done := make(chan struct{})
	go func() {
		Errorf("full buffer probe")
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		unblock()
		<-done
		t.Fatal("logging blocked on a full SLS buffer")
	}
	if !strings.Contains(output.String(), "full buffer probe") {
		t.Fatal("the local log was lost when SLS was full")
	}
}

func TestFatalFlushesBeforeExit(t *testing.T) {
	for _, method := range []string{"Fatal", "Fatalf", "SLog.Fatal", "SLog.Fatalf"} {
		t.Run(method, func(t *testing.T) {
			output := runFatalProcess(t, method, false)
			if !strings.Contains(output, "SLS_REQUEST_DELIVERED") {
				t.Fatalf("fatal log was not flushed before exit: %s", output)
			}
			if !strings.Contains(output, "failure at 100%") {
				t.Fatalf("fatal message was changed: %s", output)
			}
		})
	}
}

func TestFatalFlushHasDeadline(t *testing.T) {
	start := time.Now()
	output := runFatalProcess(t, "Fatalf", true)
	if elapsed := time.Since(start); elapsed > fatalFlushTimeout+2*time.Second {
		t.Fatalf("fatal exceeded flush deadline: %s", elapsed)
	}
	if !strings.Contains(output, "SLS_REQUEST_STARTED") || !strings.Contains(output, "timed out flushing") {
		t.Fatalf("expected an attempted send and a bounded flush timeout: %s", output)
	}
}

func TestFatalWaitsForExistingClose(t *testing.T) {
	output := runFatalProcess(t, "already-closing", false)
	if !strings.Contains(output, "SLS_REQUEST_DELIVERED") {
		t.Fatalf("Fatal interrupted an existing flush: %s", output)
	}
}

func runFatalProcess(t *testing.T, method string, stalled bool) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestFatalHelperProcess$")
	cmd.Env = append(os.Environ(), "ALILOG_TEST_FATAL="+method, fmt.Sprintf("ALILOG_TEST_STALLED=%t", stalled))
	output, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		t.Fatalf("fatal subprocess did not exit: %v\n%s", ctx.Err(), output)
	}
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 1 {
		t.Fatalf("fatal exit = %v, want status 1; output: %s", err, output)
	}
	return string(output)
}

func TestFatalHelperProcess(t *testing.T) {
	method := os.Getenv("ALILOG_TEST_FATAL")
	if method == "" {
		return
	}
	SetConfig(testSlsConfig("test-project", "test-store"))
	config := producer.GetDefaultProducerConfig()
	config.Endpoint = "http://sls.invalid"
	config.AccessKeyID, config.AccessKeySecret = "test-key", "test-secret"
	config.MaxBlockSec = 0
	config.LingerMs = 100
	config.HTTPClient = &http.Client{Transport: testRoundTripper(func(r *http.Request) (*http.Response, error) {
		io.Copy(io.Discard, r.Body)
		fmt.Println("SLS_REQUEST_STARTED")
		if os.Getenv("ALILOG_TEST_STALLED") == "true" {
			<-r.Context().Done()
			return nil, r.Context().Err()
		}
		fmt.Println("SLS_REQUEST_DELIVERED")
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
	})}
	producerInstance = producer.InitProducer(config)
	producerInstance.Start()
	// This defer deliberately cannot run: the Fatal implementation must flush.
	defer CloseSlsLog(1000)
	switch method {
	case "Fatal":
		Fatal(errors.New("failure at 100%"))
	case "Fatalf":
		Fatalf("failure at %d%%", 100)
	case "SLog.Fatal":
		New("test-project", "test-store").Fatal(errors.New("failure at 100%"))
	case "SLog.Fatalf":
		New("test-project", "test-store").Fatalf("failure at %d%%", 100)
	case "already-closing":
		Errorf("queued before shutdown")
		go SafeCloseSlsLog()
		for currentProducer() != nil {
			time.Sleep(time.Millisecond)
		}
		Fatalf("failure at %d%%", 100)
	default:
		t.Fatalf("unknown fatal method: %s", method)
	}
}
