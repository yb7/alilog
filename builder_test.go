package alilog

import (
	"bytes"
	"strings"
	"testing"
)

func TestSetConfigParsesEnvironmentTags(t *testing.T) {
	resetTestSlsConfig(t)
	t.Setenv("ALILOG_TAGS", "application = 'systemctl-api'\ntopic = 'test-topic'")
	SetConfig(testSlsConfig("test-project", "test-store"))
	tags := currentSlsConfig().Tags
	if tags["application"] != "systemctl-api" || tags["topic"] != "test-topic" {
		t.Fatalf("environment tags were not parsed: %#v", tags)
	}
}

func TestSetConfigReportsInvalidEnvironmentTags(t *testing.T) {
	resetTestSlsConfig(t)
	t.Setenv("ALILOG_TAGS", "application = 'unterminated-secret")
	var output bytes.Buffer
	previousOutput := stdError.Writer()
	stdError.SetOutput(&output)
	t.Cleanup(func() { stdError.SetOutput(previousOutput) })

	SetConfig(testSlsConfig("test-project", "test-store"))
	config := currentSlsConfig()
	if !config.IsValid() || config.ProjectName != "test-project" || config.LogStore != "test-store" {
		t.Fatalf("invalid optional tags prevented configuration: %#v", config)
	}
	if len(config.Tags) != 0 {
		t.Errorf("invalid TOML produced tags: %#v", config.Tags)
	}
	if !strings.Contains(output.String(), "ALILOG_TAGS") {
		t.Errorf("invalid tags were not reported: %q", output.String())
	}
	if strings.Contains(output.String(), "unterminated-secret") {
		t.Error("invalid tag diagnostics exposed the original value")
	}
}

func TestSetConfigPreservesExplicitTags(t *testing.T) {
	resetTestSlsConfig(t)
	t.Setenv("ALILOG_TAGS", "application = 'environment'\ntopic = 'environment-topic'")
	config := testSlsConfig("test-project", "test-store")
	config.Tags = map[string]string{"application": "explicit", "topic": "explicit-topic"}
	SetConfig(config)
	tags := currentSlsConfig().Tags
	if tags["application"] != "explicit" || tags["topic"] != "explicit-topic" {
		t.Fatalf("environment overwrote explicit tags: %#v", tags)
	}
}
