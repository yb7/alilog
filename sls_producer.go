package alilog

import (
	"sync"
	"time"

	"github.com/aliyun/aliyun-log-go-sdk/producer"
)

var producerInstance *producer.Producer
var producerMu sync.RWMutex
var producerCloseDone chan struct{}

func currentProducer() *producer.Producer {
	producerMu.RLock()
	defer producerMu.RUnlock()
	return producerInstance
}

func StartSlsLog() {
	config := currentSlsConfig()
	if !config.IsValid() {
		stdInfo.Println("sls config has not been inited")
		return
	}
	producerMu.Lock()
	defer producerMu.Unlock()
	if producerInstance != nil || producerCloseDone != nil {
		return
	}
	// https://github.com/aliyun/aliyun-log-go-sdk/blob/7cb5da33b5282aa0ea14bf56697ded4ce5818d37/producer/README.md?plain=1
	producerConfig := producer.GetDefaultProducerConfig()
	// 单个 producer 实例能缓存的日志大小上限，这里设置为5MB。
	producerConfig.TotalSizeLnBytes = 5 * 1024 * 1024
	// Keep logging from blocking business goroutines unless explicitly requested.
	producerConfig.MaxBlockSec = config.MaxBlockSec
	// 单个 producer 实例能缓存的日志大小上限，这里设置为50k。
	producerConfig.MaxBatchSize = 50 * 1024
	// 当一个 ProducerBatch 中缓存的日志条数大于等于 batchCountThreshold 时，该 batch 将被发送，默认为 4096，这里设置成20条。
	producerConfig.MaxBatchCount = 20

	producerConfig.Endpoint = config.EndPoint
	producerConfig.AccessKeyID = config.AccessKeyID
	producerConfig.AccessKeySecret = config.AccessKeySecret
	producerInstance = producer.InitProducer(producerConfig)
	producerInstance.Start()
}

func beginProducerClose() <-chan struct{} {
	producerMu.Lock()
	defer producerMu.Unlock()
	if producerInstance == nil {
		return producerCloseDone
	}
	p := producerInstance
	producerInstance = nil
	done := make(chan struct{})
	producerCloseDone = done
	go func() {
		// SafeClose waits for the dispatcher and workers. SDK Close can see an
		// empty queue between dequeueing and registering a worker and return early.
		p.SafeClose()
		producerMu.Lock()
		close(done)
		producerCloseDone = nil
		producerMu.Unlock()
	}()
	return done
}

func SafeCloseSlsLog() {
	if done := beginProducerClose(); done != nil {
		<-done
	}
}
func CloseSlsLog(timeoutMs int64) {
	done := beginProducerClose()
	if done == nil {
		return
	}
	// Bound the whole drain, including the SDK's wait for its mover. The SDK
	// may keep draining in the background after the caller's deadline expires.
	timer := time.NewTimer(time.Duration(timeoutMs) * time.Millisecond)
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
		stdError.Println("timed out flushing SLS logs")
	}
}

const fatalFlushTimeout = 3 * time.Second

func flushSlsBeforeExit() {
	CloseSlsLog(fatalFlushTimeout.Milliseconds())
}
