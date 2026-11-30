package alilog

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	sls "github.com/aliyun/aliyun-log-go-sdk"
	"github.com/aliyun/aliyun-log-go-sdk/producer"
	"github.com/pierrec/lz4"
)

type testRoundTripper func(*http.Request) (*http.Response, error)

func (f testRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

type capturedSLSRequest struct {
	host  string
	path  string
	group *sls.LogGroup
}

// Tests replacing the package globals must not use t.Parallel.
func resetTestSlsConfig(t *testing.T) {
	t.Helper()
	t.Setenv("ALILOG_PROJECT_NAME", "")
	t.Setenv("ALILOG_LOG_STORE", "")
	t.Setenv("ALILOG_TAGS", "")
	configMu.Lock()
	previous := slsConfig
	slsConfig = nil
	configMu.Unlock()
	t.Cleanup(func() {
		configMu.Lock()
		slsConfig = previous
		configMu.Unlock()
	})
}

func testSlsConfig(project, store string) *SlsConfig {
	return &SlsConfig{
		AccessKeyID:     "test-key",
		AccessKeySecret: "test-secret",
		EndPoint:        "http://sls.invalid",
		ProjectName:     project,
		LogStore:        store,
	}
}

// Capture the real SDK request in memory, before any network operation.
func captureSLSRequests(t *testing.T) func() capturedSLSRequest {
	t.Helper()
	requests := make(chan capturedSLSRequest, 32)
	config := producer.GetDefaultProducerConfig()
	config.Endpoint = "http://sls.invalid"
	config.AccessKeyID = "test-key"
	config.AccessKeySecret = "test-secret"
	config.MaxBatchCount = 1
	config.LingerMs = 100
	config.Retries = 0
	config.MaxBlockSec = 0
	config.AllowLogLevel = "error"
	config.HTTPClient = &http.Client{Transport: testRoundTripper(func(r *http.Request) (*http.Response, error) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, err
		}
		if r.Header.Get("x-log-compresstype") == "lz4" {
			size, err := strconv.Atoi(r.Header.Get("x-log-bodyrawsize"))
			if err != nil {
				return nil, err
			}
			decoded := make([]byte, size)
			n, err := lz4.UncompressBlock(body, decoded)
			if err != nil {
				return nil, err
			}
			body = decoded[:n]
		}
		group := &sls.LogGroup{}
		if err := group.Unmarshal(body); err != nil {
			return nil, err
		}
		select {
		case requests <- capturedSLSRequest{host: r.URL.Host, path: r.URL.Path, group: group}:
		default:
			return nil, fmt.Errorf("too many captured SLS requests")
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader("")),
			Request:    r,
		}, nil
	})}
	testProducer := producer.InitProducer(config)
	testProducer.Start()
	producerMu.Lock()
	previous := producerInstance
	producerInstance = testProducer
	producerMu.Unlock()
	t.Cleanup(func() {
		producerMu.Lock()
		producerInstance = previous
		producerMu.Unlock()
		testProducer.SafeClose()
	})
	return func() capturedSLSRequest {
		t.Helper()
		select {
		case request := <-requests:
			return request
		case <-time.After(5 * time.Second):
			t.Fatal("no SLS request received")
			return capturedSLSRequest{}
		}
	}
}

func slsFields(t *testing.T, request capturedSLSRequest) map[string]string {
	t.Helper()
	if len(request.group.Logs) != 1 {
		t.Fatalf("expected one log in SLS request, got %d", len(request.group.Logs))
	}
	fields := make(map[string]string)
	for _, content := range request.group.Logs[0].Contents {
		fields[content.GetKey()] = content.GetValue()
	}
	return fields
}

func TestWithFieldsReachSLSPayload(t *testing.T) {
	resetTestSlsConfig(t)
	SetConfig(testSlsConfig("test-project", "test-store"))
	next := captureSLSRequests(t)

	New("test-project", "test-store").
		WithTraceId("request-42").
		With("tenantId", "tenant-42").
		With("count", 3).
		With("payload", struct {
			Enabled bool `json:"enabled"`
		}{Enabled: true}).
		With("unsupported", func() {}).
		Errorf("capture")

	fields := slsFields(t, next())
	for key, want := range map[string]string{
		"tenantId": "tenant-42",
		"count":    "3",
		"payload":  `{"enabled":true}`,
		"traceId":  `["request-42"]`,
	} {
		if got := fields[key]; got != want {
			t.Errorf("SLS field %q = %q, want %q", key, got, want)
		}
	}
	if _, ok := fields["unsupported"]; ok {
		t.Error("unsupported value must not produce an empty SLS field")
	}
}

func TestDefaultLoggersCreatedBeforeConfigUseCurrentRoute(t *testing.T) {
	resetTestSlsConfig(t)
	loggers := map[string]*SLog{
		"trace":          WithTraceId("startup"),
		"field":          LogWith("component", "startup"),
		"context":        WithContext(context.Background()),
		"derived_fields": LogWith("component", "startup").With("count", 1),
		"derived_trace":  WithTraceId("startup").With("component", "startup"),
	}
	SetConfig(testSlsConfig("first-project", "first-store"))
	next := captureSLSRequests(t)
	for name, logger := range loggers {
		t.Run(name, func(t *testing.T) {
			logger.Errorf("startup route")
			assertSLSRoute(t, next(), "first-project", "first-store")
		})
	}

	SetConfig(testSlsConfig("second-project", "second-store"))
	for name, logger := range loggers {
		t.Run(name+"_after_reconfigure", func(t *testing.T) {
			logger.Errorf("updated route")
			assertSLSRoute(t, next(), "second-project", "second-store")
		})
	}
}

func TestExplicitLoggerKeepsItsRoute(t *testing.T) {
	resetTestSlsConfig(t)
	logger := New("explicit-project", "explicit-store").With("component", "explicit")
	SetConfig(testSlsConfig("first-project", "first-store"))
	next := captureSLSRequests(t)
	logger.Errorf("first route")
	assertSLSRoute(t, next(), "explicit-project", "explicit-store")

	SetConfig(testSlsConfig("second-project", "second-store"))
	logger.WithTraceId("explicit-request").Errorf("second route")
	assertSLSRoute(t, next(), "explicit-project", "explicit-store")
}

func assertSLSRoute(t *testing.T, request capturedSLSRequest, project, store string) {
	t.Helper()
	if want := project + ".sls.invalid"; request.host != want {
		t.Errorf("SLS host = %q, want %q", request.host, want)
	}
	if want := "/logstores/" + store; request.path != want {
		t.Errorf("SLS path = %q, want %q", request.path, want)
	}
}
