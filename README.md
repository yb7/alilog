## 初始化

```go
alilog.InitFromConfigFile(os.Getenv("ALILOG_CONFIG"))
alilog.StartSlsLog()
defer alilog.CloseSlsLog(3000)
```

也可以先调用 `alilog.SetConfig(config)`，再调用 `StartSlsLog()`。`SetConfig` 保存配置及 `Tags` map 的副本；修改传入的对象不会自动更新日志配置，需要再次调用 `SetConfig`。producer 的连接和缓冲参数在 `StartSlsLog` 时读取。

## 缓冲区满时的行为

`SlsConfig.MaxBlockSec` 控制 SLS 缓冲区满时，业务 goroutine 等待可用空间的时间，单位为秒：

- `0`（默认）：立即放弃该条日志的 SLS 上传，并输出发送错误；该条日志的本地输出仍然保留。
- 正数：最多等待指定秒数，超时后放弃该条日志的 SLS 上传。
- 负数：沿用 SDK 的无限等待行为。只有显式设置才会启用；SLS 持续不可用时，记录日志的业务 goroutine 可能一直阻塞。

例如，在通过 JSON 文件初始化时，设置 `"MaxBlockSec": 2` 可允许最多等待 2 秒。未配置该字段时，不会因等待 SLS 缓冲空间而阻塞业务请求。

本库将 producer 缓冲上限设置为 5 MiB，单批大小为 50 KiB，单批条数为 20；下方 SDK 参数表中的默认值不代表本库实际采用的所有值。

## 默认 logger 与固定路由

`LogWith`、包级 `WithTraceId`、`WithContext` 等创建的默认 logger，在输出日志时读取当前配置中的 `ProjectName` 和 `LogStore`。可以在包级变量中创建 logger，随后在 `main` 中完成配置和启动：

```go
var serviceLog = alilog.LogWith("service", "sms")

func main() {
    alilog.InitFromConfigFile(os.Getenv("ALILOG_CONFIG"))
    alilog.StartSlsLog()
    defer alilog.CloseSlsLog(3000)

    serviceLog.Infof("服务已启动")
}
```

配置并启动之前的日志只输出到本地，不会补传。显式调用 `alilog.New(projectName, logStoreName)` 创建的 logger 使用指定的固定路由，不随默认配置中的 project/logstore 改变。

## Trace 与 context

`WithTraceId` 仍然修改当前 logger，并返回自身，因此原有的 `log.WithTraceId("jobId=123")` 写法继续有效。`With` 保留已有 trace，并创建独立的字段 map 和 trace 切片。`WithContext`、`CreateLogContext` 和 `AppendTraceIdToContext` 同样复制日志参数，子 logger 或子 context 追加 trace 不会影响父级或兄弟分支。

需要把新增 trace 传给后续调用时，应显式传递派生的 context：

```go
log := alilog.WithContext(ctx).WithTraceId("jobId=123")
childCtx := log.CreateLogContext(ctx)
childCtx = alilog.AppendTraceIdToContext(childCtx, "sourceId=456")
alilog.WithContext(childCtx).With("status", "done").Infof("处理完成")
```

并发任务应各自从 context 派生 logger，避免同时对同一个 logger 调用 `WithTraceId`。字段 map 的复制不会深拷贝字段值中保存的指针、map 或 slice。

## 退出前刷新

包级和 `SLog` 上的 `Fatal` / `Fatalf` 在记录错误后，会在退出前尝试刷新 SLS 缓冲区，最多等待 3000 毫秒，然后以状态码 1 退出。刷新超时不会继续等待，也不保证尚未发送的日志已经被 SLS 接收。若显式配置了 `MaxBlockSec`，记录错误时的入队等待发生在这段刷新时间之前。

正常退出时仍应调用 `CloseSlsLog(timeoutMs)`，超时限制覆盖整个刷新等待过程；超时返回后，底层 SDK 可能继续在后台排空缓冲区。重复调用 `CloseSlsLog` 或 `Fatal` 会等待同一次刷新。`SafeCloseSlsLog()` 则等待刷新完成，不设置超时。

已启动或正在关闭时，重复调用 `StartSlsLog()` 会被忽略。若要重新应用 producer 的连接或缓冲配置，需要更新配置，等待关闭完成后再调用 `StartSlsLog()`。

`os.Exit` 不会执行 defer；`Fatal` 的刷新只覆盖它自身的退出路径，不会替应用注册信号处理或刷新其他资源。

## producer SDK 参数参考

[参考链接](https://github.com/aliyun/aliyun-log-go-sdk/blob/7cb5da33b5282aa0ea14bf56697ded4ce5818d37/producer/README.md?plain=1)

| 参数                | 类型   | 描述                                                         |
| ------------------- | ------ | ------------------------------------------------------------ |
| TotalSizeLnBytes    | Int64  | 单个 producer 实例能缓存的日志大小上限，默认为 100MB。       |
| MaxIoWorkerCount    | Int64  | 单个producer能并发的最多groutine的数量，默认为50，该参数用户可以根据自己实际服务器的性能去配置。 |
| MaxBlockSec         | Int    | producer 可用空间不足时，send 方法等待可用空间的最大秒数。SDK 默认 60 秒，本库通过 `SlsConfig.MaxBlockSec` 设置，默认 0，空间不足时立即返回错误；正数为最多等待秒数，负数为无限等待。 |
| MaxBatchSize        | Int64  | 当一个 ProducerBatch 中缓存的日志大小大于等于 batchSizeThresholdInBytes 时，该 batch 将被发送，默认为 512 KB，最大可设置成 5MB。 |
| MaxBatchCount       | Int    | 当一个 ProducerBatch 中缓存的日志条数大于等于 batchCountThreshold 时，该 batch 将被发送，默认为 4096，最大可设置成 40960。 |
| LingerMs            | Int64  | 一个 ProducerBatch 从创建到可发送的逗留时间，默认为 2 秒，最小可设置成 100 毫秒。 |
| Retries             | Int    | 如果某个 ProducerBatch 首次发送失败，能够对其重试的次数，默认为 10 次。<br/>如果 retries 小于等于 0，该 ProducerBatch 首次发送失败后将直接进入失败队列。 |
| MaxReservedAttempts | Int    | 每个 ProducerBatch 每次被尝试发送都对应着一个 Attemp，此参数用来控制返回给用户的 attempt 个数，默认只保留最近的 11 次 attempt 信息。<br/>该参数越大能让您追溯更多的信息，但同时也会消耗更多的内存。 |
| BaseRetryBackoffMs  | Int64  | 首次重试的退避时间，默认为 100 毫秒。 Producer 采样指数退避算法，第 N 次重试的计划等待时间为 baseRetryBackoffMs * 2^(N-1)。 |
| MaxRetryBackoffMs   | Int64  | 重试的最大退避时间，默认为 50 秒。                           |
| AdjustShargHash     | Bool   | 如果调用 send 方法时指定了 shardHash，该参数用于控制是否需要对其进行调整，默认为 true。 |
| Buckets             | Int    | 当且仅当 adjustShardHash 为 true 时，该参数才生效。此时，producer 会自动将 shardHash 重新分组，分组数量为 buckets。<br/>如果两条数据的 shardHash 不同，它们是无法合并到一起发送的，会降低 producer 吞吐量。将 shardHash 重新分组后，能让数据有更多地机会被批量发送。该参数的取值范围是 [1, 256]，且必须是 2 的整数次幂，默认为 64。 |
| AllowLogLevel       | String | 设置日志输出级别，默认值是Info,consumer中一共有4种日志输出级别，分别为debug,info,warn和error。 |
| LogFileName         | String | 日志文件输出路径，不设置的话默认输出到stdout。               |
| IsJsonType          | Bool   | 是否格式化文件输出格式，默认为false。                        |
| LogMaxSize          | Int    | 单个日志存储数量，默认为10M。                                |
| LogMaxBackups       | Int    | 日志轮转数量，默认为10。                                     |
| LogCompass          | Bool   | 是否使用gzip 压缩日志，默认为false。                         |
| Endpoint            | String | 服务入口，关于如何确定project对应的服务入口可参考文章[服务入口](https://help.aliyun.com/document_detail/29008.html?spm=a2c4e.11153940.blogcont682761.14.446e7720gs96LB)。 |
| AccessKeyID         | String | 账户的AK id。                                                |
| AccessKeySecret     | String | 账户的AK 密钥。                                              |
| NoRetryStatusCodeList  | []int  | 用户配置的不需要重试的错误码列表，当发送日志失败时返回的错误码在列表中，则不会重试。默认包含400，404两个值。                 |
| UpdateStsToken      | Func   | 函数类型，该函数内去实现自己的获取ststoken 的逻辑，producer 会自动刷新ststoken并放入client 当中。
| StsTokenShutDown    | channel| 关闭ststoken 自动刷新的通讯信道，当该信道关闭时，不再自动刷新ststoken值。当producer关闭的时候，该参数不为nil值，则会主动调用close去关闭该信道停止ststoken的自动刷新。 |
