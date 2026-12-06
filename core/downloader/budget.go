package downloader

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	MaxTaskConnections = 4
	defaultIdleTimeout = 30 * time.Second
)

type idleTimeoutKey struct{}

// WithIdleTimeout 覆盖当前流式下载上下文的响应头等待与单次读停滞超时（<=0 时使用默认 30 秒）。
func WithIdleTimeout(ctx context.Context, d time.Duration) context.Context {
	if d <= 0 {
		return ctx
	}
	return context.WithValue(ctx, idleTimeoutKey{}, d)
}

func idleTimeoutFromContext(ctx context.Context) time.Duration {
	if d, ok := ctx.Value(idleTimeoutKey{}).(time.Duration); ok && d > 0 {
		return d
	}
	return defaultIdleTimeout
}

type Budget struct {
	connections chan struct{}
	processes   chan struct{}
	hosts       [32]chan struct{}
	global      bandwidth
}

func NewBudget(limit int64) *Budget {
	b := &Budget{connections: make(chan struct{}, 12), processes: make(chan struct{}, 2)}
	for i := range b.hosts {
		b.hosts[i] = make(chan struct{}, 6)
	}
	b.SetLimit(limit)
	return b
}

func (b *Budget) SetLimit(limit int64) { b.global.rate.Store(limit) }

type taskBudget struct {
	b           *Budget
	requests    chan struct{}
	rate        bandwidth
	bytes       atomic.Int64
	connections int
	adaptive    bool
}

type budgetKey struct{}

func (b *Budget) Task(ctx context.Context, connections int, adaptive bool, limit int64) context.Context {
	t := &taskBudget{b: b, requests: make(chan struct{}, MaxTaskConnections),
		connections: min(max(1, connections), MaxTaskConnections), adaptive: adaptive}
	t.rate.rate.Store(limit)
	return context.WithValue(ctx, budgetKey{}, t)
}

type workspaceKey struct{}

func WithWorkspace(ctx context.Context, dir string) context.Context {
	return context.WithValue(ctx, workspaceKey{}, dir)
}

func PersistentWorkspace(ctx context.Context) bool {
	dir, _ := ctx.Value(workspaceKey{}).(string)
	return dir != ""
}

// ResourceWorkspaceKey 返回稳定资源身份对应的工作区子目录名。
func ResourceWorkspaceKey(id string) string {
	digest := sha256.Sum256([]byte(id))
	return hex.EncodeToString(digest[:])
}

// ExistingWorkSubdirectories 一次性扫描持久工作区中已存在的子目录名，避免为未下载章节空建目录。
func ExistingWorkSubdirectories(ctx context.Context) map[string]bool {
	root, _ := ctx.Value(workspaceKey{}).(string)
	if root == "" {
		return nil
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	existing := make(map[string]bool, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			existing[entry.Name()] = true
		}
	}
	return existing
}

// ResourceWorkspace 按稳定身份分配独占工作目录。CLI 默认使用一次性工作目录。
func ResourceWorkspace(ctx context.Context, id string) (string, func(), error) {
	if root, _ := ctx.Value(workspaceKey{}).(string); root != "" {
		dir, err := WorkSubdirectory(root, ResourceWorkspaceKey(id))
		return dir, func() {}, err
	}
	dir, err := os.MkdirTemp("", "mfetch-media-*")
	return dir, func() {
		if dir != "" {
			_ = os.RemoveAll(dir)
		}
	}, err
}

// WorkSubdirectory 仅接受任务根内的常规目录，拒绝恢复时替换的链接。
func WorkSubdirectory(root, name string) (string, error) {
	if !filepath.IsLocal(name) || filepath.Base(name) != name {
		return "", ErrPathTraversal
	}
	parent, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", err
	}
	dir := filepath.Join(parent, name)
	if err := os.Mkdir(dir, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return "", err
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", ErrPathTraversal
	}
	actual, err := filepath.EvalSymlinks(dir)
	if err != nil || (actual != dir && (runtime.GOOS != "windows" || !strings.EqualFold(actual, dir))) {
		return "", ErrPathTraversal
	}
	return dir, nil
}

func taskNetwork(ctx context.Context) *taskBudget {
	t, _ := ctx.Value(budgetKey{}).(*taskBudget)
	return t
}

func NetworkBytes(ctx context.Context) int64 {
	if t := taskNetwork(ctx); t != nil {
		return t.bytes.Load()
	}
	return 0
}

func reserve(ctx context.Context, gates ...chan struct{}) (func(), error) {
	release := func(n int) {
		for i := n - 1; i >= 0; i-- {
			<-gates[i]
		}
	}
	for i, gate := range gates {
		select {
		case gate <- struct{}{}:
		case <-ctx.Done():
			release(i)
			return nil, ctx.Err()
		}
	}
	return func() { release(len(gates)) }, nil
}

func LimitProcessing(ctx context.Context) (func(), error) {
	if t := taskNetwork(ctx); t != nil {
		return reserve(ctx, t.b.processes)
	}
	return func() {}, ctx.Err()
}

// Do 通过当前任务的网络预算、限速器和字节统计执行 HTTP 请求。
func Do(client *http.Client, req *http.Request) (*http.Response, error) {
	return openResponse(client, req)
}

func openResponse(client *http.Client, req *http.Request) (*http.Response, error) {
	t := taskNetwork(req.Context())
	release := func() {}
	if t != nil {
		var bucket uint32
		for _, char := range req.URL.Hostname() {
			bucket = bucket*31 + uint32(char)
		}
		var err error
		release, err = reserve(req.Context(), t.requests, t.b.hosts[bucket%uint32(len(t.b.hosts))], t.b.connections)
		if err != nil {
			return nil, err
		}
	}
	idleTimeout := idleTimeoutFromContext(req.Context())
	ctx, cancel := context.WithCancelCause(req.Context())
	timer := time.AfterFunc(idleTimeout, func() { cancel(errNetworkIdle) })
	req = req.WithContext(ctx)
	transferClient := *client
	// 流式文件传输严禁继承 API 客户端的总耗时超时；改由响应头等待 + 每次读停滞检测控制。
	transferClient.Timeout = 0
	resp, err := transferClient.Do(req)
	timer.Stop()
	if err != nil {
		release()
		if errors.Is(context.Cause(ctx), errNetworkIdle) {
			err = errNetworkIdle
		}
		cancel(nil)
		return nil, err
	}
	resp.Body = &measuredBody{
		ReadCloser:  resp.Body,
		ctx:         ctx,
		task:        t,
		idleTimeout: idleTimeout,
		release:     release,
		cancel:      cancel,
	}
	return resp, nil
}

type networkIdleError struct{}

func (networkIdleError) Error() string { return "等待 HTTP 数据超时" }
func (networkIdleError) Unwrap() error { return context.DeadlineExceeded }

// ErrNetworkIdle 表示等待响应头或流式读取期间发生无字节推进停滞超时。
var ErrNetworkIdle error = networkIdleError{}
var errNetworkIdle error = ErrNetworkIdle

type bandwidth struct {
	rate atomic.Int64
	mu   sync.Mutex
	next time.Time
}

func (b *bandwidth) read(ctx context.Context, p []byte, read func([]byte) (int, error)) (int, error) {
	if b.rate.Load() == 0 {
		return read(p)
	}
	b.mu.Lock()
	now := time.Now()
	rate := b.rate.Load()
	if rate == 0 {
		b.mu.Unlock()
		return read(p)
	}
	start := now
	if b.next.After(start) {
		start = b.next
	}
	end := start.Add(time.Duration(int64(time.Second) * int64(len(p)) / rate))
	b.next = end
	b.mu.Unlock()
	timer := time.NewTimer(end.Sub(now))
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return 0, ctx.Err()
	case <-timer.C:
		return read(p)
	}
}

type measuredBody struct {
	io.ReadCloser
	ctx         context.Context
	task        *taskBudget
	idleTimeout time.Duration
	release     func()
	cancel      context.CancelCauseFunc
	once        sync.Once
}

func (b *measuredBody) readWithIdle(p []byte) (int, error) {
	timer := time.AfterFunc(b.idleTimeout, func() { b.cancel(errNetworkIdle) })
	n, err := b.ReadCloser.Read(p)
	timer.Stop()
	if errors.Is(context.Cause(b.ctx), errNetworkIdle) {
		return n, errNetworkIdle
	}
	return n, err
}

func (b *measuredBody) Read(p []byte) (int, error) {
	t := b.task
	if t == nil {
		return b.readWithIdle(p)
	}
	for _, rate := range []int64{t.rate.rate.Load(), t.b.global.rate.Load()} {
		if rate > 0 {
			p = p[:min(int64(len(p)), max(1, rate/20))]
		}
	}
	n, err := t.rate.read(b.ctx, p, func(p []byte) (int, error) {
		return t.b.global.read(b.ctx, p, b.readWithIdle)
	})
	t.bytes.Add(int64(n))
	return n, err
}

func (b *measuredBody) Close() error {
	defer b.once.Do(func() {
		b.release()
		b.cancel(nil)
	})
	return b.ReadCloser.Close()
}
