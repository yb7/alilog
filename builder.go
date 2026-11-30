package alilog

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"

	"github.com/pelletier/go-toml/v2"
)

var slsConfig *SlsConfig = nil
var configMu sync.RWMutex

type SlsConfig struct {
	AccessKeyID     string
	AccessKeySecret string
	EndPoint        string
	ProjectName     string
	LogStore        string
	Topic           string
	Tags            map[string]string
	// MaxBlockSec controls how long enqueueing waits when the SLS buffer is full.
	// Zero (the default) drops the SLS copy immediately; a negative value waits indefinitely.
	MaxBlockSec int
}

func (s *SlsConfig) IsValid() bool {
	notValid := s == nil || len(s.AccessKeyID) == 0 || len(s.AccessKeySecret) == 0 || len(s.EndPoint) == 0
	return !notValid
}

// currentSlsConfig returns an immutable configuration snapshot.
func currentSlsConfig() *SlsConfig {
	configMu.RLock()
	defer configMu.RUnlock()
	return slsConfig
}

func SetConfig(config *SlsConfig) {
	if config == nil {
		return
	}
	next := *config
	if config.Tags != nil {
		next.Tags = make(map[string]string, len(config.Tags))
		for k, v := range config.Tags {
			next.Tags[k] = v
		}
	}

	if len(next.ProjectName) == 0 && len(os.Getenv("ALILOG_PROJECT_NAME")) > 0 {
		next.ProjectName = os.Getenv("ALILOG_PROJECT_NAME")
	}
	if len(next.LogStore) == 0 && len(os.Getenv("ALILOG_LOG_STORE")) > 0 {
		next.LogStore = os.Getenv("ALILOG_LOG_STORE")
	}
	if len(next.Tags) == 0 && len(os.Getenv("ALILOG_TAGS")) > 0 {
		tags := make(map[string]string)
		if err := toml.Unmarshal([]byte(os.Getenv("ALILOG_TAGS")), &tags); err != nil {
			stdError.Println("invalid ALILOG_TAGS: expected TOML key/value pairs")
		} else {
			next.Tags = tags
		}
	}
	configMu.Lock()
	slsConfig = &next
	configMu.Unlock()
}

func InitFromConfigFile(cfgFile string) {
	if len(cfgFile) == 0 {

		stdInfo.Println("missing sls start up config file")
		return
	}
	stdInfo.Println("init througth ALILOG_CONFIG(config file)")
	if _, err := os.Stat(cfgFile); os.IsNotExist(err) {
		panic(fmt.Sprintf("sls config file[%s], not exist", cfgFile))
	}
	data, err := os.ReadFile(cfgFile)
	if err != nil {
		panic(fmt.Errorf("error[%s] when read sls config file: %s", err.Error(), cfgFile))
	}
	var slsConfigFromFile = &SlsConfig{}
	err = json.Unmarshal(data, slsConfigFromFile)
	if err != nil {
		panic(fmt.Errorf("error[%s] when unmarshal sls config\n %s", err.Error(), string(data)))
	}
	SetConfig(slsConfigFromFile)
	// stdInfo.Println("SLS CONFIG start")
	// stdInfo.Println(string(data))
	// stdInfo.Println("SLS CONFIG end")
}

func assertNotEmpty(key, value string) {
	if len(strings.TrimSpace(value)) == 0 {
		panic(fmt.Errorf("%s is empty", key))
	}
}
