package downloader

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"media-fetcher/pkg/fsutil"
)

var errRangeUnsupported = errors.New("服务器不支持请求的 Range")

type rangeIdentity struct {
	URLHash  [32]byte
	ETag     string
	Modified string
	Size     int64
}

type rangePiece struct {
	Start, End int64 // 半开区间。
	Sum        [32]byte
}

type rangeCheckpoint struct {
	Identity [32]byte
	Size     int64
	Chunk    int64
	Pieces   map[int64]rangePiece
}

func rangeReply(ctx context.Context, client *http.Client, raw string, opts DownloadOptions, start, end int64, expected rangeIdentity) (*http.Response, rangeIdentity, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return nil, rangeIdentity{}, err
	}
	ApplySafeHeaders(req, opts.Headers, opts.UserAgent, opts.Referer)
	req.Header.Set("Accept-Encoding", "identity")
	req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", start, end-1))
	if strongETag(expected.ETag) {
		req.Header.Set("If-Range", expected.ETag)
	}
	resp, err := openResponse(client, req)
	if err != nil {
		return nil, rangeIdentity{}, err
	}
	fail := func(err error) (*http.Response, rangeIdentity, error) {
		resp.Body.Close()
		return nil, rangeIdentity{}, err
	}
	if resp.StatusCode != http.StatusPartialContent {
		status := &HTTPStatusError{resp.StatusCode}
		if resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusRequestedRangeNotSatisfiable {
			return fail(errors.Join(errRangeUnsupported, status))
		}
		if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable {
			return fail(&rangeBusy{status, retryAfter(resp.Header.Get("Retry-After"))})
		}
		return fail(status)
	}
	if coding := resp.Header.Get("Content-Encoding"); coding != "" && !strings.EqualFold(coding, "identity") {
		return fail(errors.Join(errRangeUnsupported, ErrInvalidContentRange))
	}
	a, b, size, err := parseContentRange(resp.Header.Get("Content-Range"))
	if err != nil || size <= 0 {
		return fail(ErrInvalidContentRange)
	}
	if a != start || b != end-1 || expected.Size > 0 && size != expected.Size ||
		resp.ContentLength >= 0 && resp.ContentLength != end-start {
		return fail(ErrRangeMismatch)
	}
	effectiveURL := req.URL
	if resp.Request != nil && resp.Request.URL != nil {
		effectiveURL = resp.Request.URL
	}
	identity := rangeIdentity{
		URLHash: sha256.Sum256([]byte(effectiveURL.String())),
		ETag:    resp.Header.Get("ETag"), Modified: resp.Header.Get("Last-Modified"), Size: size,
	}
	if expected.URLHash != ([32]byte{}) && (expected.URLHash != identity.URLHash ||
		expected.ETag != identity.ETag || !strongETag(expected.ETag) && expected.Modified != identity.Modified) {
		return fail(ErrRangeMismatch)
	}
	return resp, identity, nil
}

func strongETag(tag string) bool {
	return len(tag) >= 2 && len(tag) <= 512 && tag[0] == '"' && tag[len(tag)-1] == '"'
}

type rangeBusy struct {
	error
	delay time.Duration
}

func (e *rangeBusy) Unwrap() error { return e.error }

func retryAfter(raw string) time.Duration {
	if sec, err := strconv.ParseInt(raw, 10, 32); err == nil && sec > 0 {
		return time.Duration(sec) * time.Second
	}
	if at, err := http.ParseTime(raw); err == nil {
		return max(0, time.Until(at))
	}
	return 0
}

func probeRange(ctx context.Context, client *http.Client, raw string, opts DownloadOptions) (rangeIdentity, error) {
	resp, identity, err := rangeReply(ctx, client, raw, opts, 0, 1, rangeIdentity{Size: opts.ExpectedSize})
	if err != nil {
		return rangeIdentity{}, err
	}
	defer resp.Body.Close()
	if n, err := io.Copy(io.Discard, io.LimitReader(resp.Body, 2)); err != nil || n != 1 {
		return rangeIdentity{}, ErrIncompleteDownload
	}
	return identity, nil
}

func openRangeFile(final string, state *rangeCheckpoint, keep bool) (*os.File, string, error) {
	if !keep {
		f, err := os.CreateTemp(filepath.Dir(final), filepath.Base(final)+".part.")
		if err != nil {
			return nil, "", err
		}
		return f, f.Name(), nil
	}
	part := final + ".range-part"
	meta := final + ".range.json"
	if info, err := os.Lstat(meta); err == nil && info.Mode().IsRegular() && info.Size() <= 4<<20 {
		var saved rangeCheckpoint
		raw, err := os.ReadFile(meta)
		if err == nil && json.Unmarshal(raw, &saved) == nil && saved.Identity == state.Identity && saved.Size == state.Size && saved.Chunk == state.Chunk {
			for _, path := range []string{part, final} {
				if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() && info.Size() == state.Size {
					f, err := os.OpenFile(path, os.O_RDWR, 0600)
					if err != nil {
						continue
					}
					verified := verifyPieces(f, state, saved.Pieces)
					if path == part || verified == state.Size {
						return f, path, nil
					}
					f.Close()
					clear(state.Pieces)
				}
			}
		}
	}
	if err := os.Remove(part); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, "", err
	}
	f, err := os.OpenFile(part, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	return f, part, err
}

func pieceEnd(start, chunk, total int64) int64 { return start + min(chunk, total-start) }

func verifyPieces(f *os.File, state *rangeCheckpoint, pieces map[int64]rangePiece) int64 {
	var verified int64
	for key, p := range pieces {
		if key < 0 || key >= state.Size || key%state.Chunk != 0 || key != p.Start ||
			p.End != pieceEnd(key, state.Chunk, state.Size) {
			continue
		}
		hash := sha256.New()
		if _, err := io.Copy(hash, io.NewSectionReader(f, p.Start, p.End-p.Start)); err == nil &&
			p.Sum == [32]byte(hash.Sum(nil)) {
			state.Pieces[key] = p
			verified += p.End - p.Start
		}
	}
	return verified
}

func saveRangeCheckpoint(file *os.File, path string, state *rangeCheckpoint) error {
	if err := file.Sync(); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".range-checkpoint-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = json.NewEncoder(f).Encode(state); err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	return fsutil.PublishFile(f.Name(), path, fsutil.StrategyReplace)
}

func (d *Downloader) downloadChunked(ctx context.Context, client *http.Client, raw, final string, opts DownloadOptions) (string, error) {
	t := taskNetwork(ctx)
	connections, adaptive := 4, true
	if t != nil {
		connections, adaptive = t.connections, t.adaptive
	}
	if opts.Connections > 0 {
		connections, adaptive = min(8, opts.Connections), opts.Adaptive
	}
	size := opts.ExpectedSize
	identity := rangeIdentity{Size: size}
	probed := t != nil || opts.Resume || size <= 0 || size >= 8<<20
	if probed {
		var err error
		identity, err = probeRange(ctx, client, raw, opts)
		if err != nil {
			return d.rangeFallback(ctx, client, raw, final, opts, err, t != nil || opts.Connections > 0)
		}
	}
	size = identity.Size
	if size <= 0 || opts.MaxBytes > 0 && size > opts.MaxBytes {
		return "", ErrIncompleteDownload
	}
	keep := opts.Resume && strongETag(identity.ETag)
	if !strongETag(identity.ETag) || size < 8<<20 {
		connections = 1
	}
	chunk := opts.ChunkSize
	if connections > 1 && adaptive {
		// 较快的连接持续领取短区间，限制末尾慢连接独占的数据量。
		chunk = min(chunk, max(1<<20, min(max(2<<20, size/128), (size-1)/int64(connections*4)+1)))
	}
	// 持久化的边界不随用户调整并发设置变化。
	if keep {
		chunk = min(opts.ChunkSize, 2<<20)
	}
	for {
		err := downloadRanges(ctx, client, raw, final, opts, identity, chunk, connections, adaptive, keep)
		var status *HTTPStatusError
		if errors.As(err, &status) && status.Code == http.StatusForbidden &&
			(connections > 1 || chunk > fallbackSmallChunk) && ctx.Err() == nil {
			chunk, connections = min(chunk, fallbackSmallChunk), 1
			continue
		}
		if err != nil {
			return d.rangeFallback(ctx, client, raw, final, opts, err, t != nil || opts.Connections > 0)
		}
		return final, nil
	}
}

func (d *Downloader) rangeFallback(ctx context.Context, client *http.Client, raw, final string, opts DownloadOptions, err error, allow bool) (string, error) {
	if allow && ctx.Err() == nil && (errors.Is(err, errRangeUnsupported) || errors.Is(err, ErrInvalidContentRange) || errors.Is(err, ErrRangeMismatch)) {
		return d.downloadSingle(ctx, client, raw, final, opts)
	}
	return "", err
}

func downloadRanges(ctx context.Context, client *http.Client, raw, final string, opts DownloadOptions, identity rangeIdentity, chunk int64, connections int, adaptive, keep bool) error {
	fingerprint := sha256.New()
	fingerprint.Write(identity.URLHash[:])
	io.WriteString(fingerprint, identity.ETag)
	state := rangeCheckpoint{Identity: [32]byte(fingerprint.Sum(nil)), Size: identity.Size, Chunk: chunk, Pieces: make(map[int64]rangePiece)}
	f, part, err := openRangeFile(final, &state, keep)
	if err != nil {
		return err
	}
	if !keep {
		defer os.Remove(part)
	}
	defer f.Close()
	size := identity.Size
	if err := f.Truncate(size); err != nil {
		return err
	}
	var confirmed int64
	for _, p := range state.Pieces {
		confirmed += p.End - p.Start
	}
	report := func() {
		if opts.OnProgress != nil {
			opts.OnProgress(confirmed, size)
		}
	}
	report()
	save := func() error {
		if !keep {
			return nil
		}
		return saveRangeCheckpoint(f, final+".range.json", &state)
	}
	lastSave := time.Now()
	workCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	var mu sync.Mutex
	var next int64
	var firstErr error
	backoff := false
	var wg sync.WaitGroup
	successes := 0
	var observedSpeed int64
	workers := connections
	if adaptive {
		workers = min(2, connections)
	}
	var worker func()
	worker = func() {
		for {
			mu.Lock()
			if adaptive && backoff && workers > 1 {
				workers--
				mu.Unlock()
				return
			}
			for next < size && state.Pieces[next].End != 0 {
				next = pieceEnd(next, chunk, size)
			}
			start := next
			if start >= size || workCtx.Err() != nil {
				mu.Unlock()
				return
			}
			end := pieceEnd(start, chunk, size)
			next = end
			speed := observedSpeed
			mu.Unlock()
			began := time.Now()
			var slowAfter time.Duration
			budget := taskNetwork(ctx)
			unlimited := budget == nil || (budget.rate.rate.Load() == 0 && budget.b.global.rate.Load() == 0)
			if adaptive && unlimited && connections > 1 && speed > 0 {
				slowAfter = max(3*time.Second, time.Duration(float64(end-start)/float64(speed)*6*float64(time.Second)))
			}
			sum, err := readRangeWithRetry(workCtx, client, raw, opts, identity, f, start, end, slowAfter, func() {
				mu.Lock()
				backoff = true
				mu.Unlock()
			})
			mu.Lock()
			if err == nil {
				state.Pieces[start] = rangePiece{Start: start, End: end, Sum: sum}
				confirmed += end - start
				report()
				if keep && time.Since(lastSave) >= time.Second {
					err = save()
					lastSave = time.Now()
				}
				successes++
				speed := int64(float64(end-start) / max(0.001, time.Since(began).Seconds()))
				if observedSpeed == 0 {
					observedSpeed = speed
				} else {
					observedSpeed = (observedSpeed*3 + speed) / 4
				}
				if adaptive && !backoff && err == nil && workers < connections && successes >= workers && size-next >= chunk {
					workers++
					wg.Go(worker)
				}
			}
			if err != nil && firstErr == nil {
				firstErr = err
				cancel()
			}
			mu.Unlock()
		}
	}
	initialWorkers := workers
	for range initialWorkers {
		wg.Go(worker)
	}
	wg.Wait()
	err = errors.Join(firstErr, ctx.Err(), save())
	if err != nil {
		return err
	}
	if confirmed != size {
		return ErrIncompleteDownload
	}
	if part == final {
		return nil
	}
	return finalizePartFile(ctx, f, part, final)
}

func readRangeWithRetry(ctx context.Context, client *http.Client, raw string, opts DownloadOptions, identity rangeIdentity, f *os.File, start, end int64, slowAfter time.Duration, backoff func()) ([32]byte, error) {
	retries, delay := opts.MaxRetries, opts.RetryDelay
	if retries <= 0 {
		retries = defaultChunkRetries
	}
	if delay <= 0 {
		delay = defaultRetryBaseDelay
	}
	for attempt := 0; ; attempt++ {
		attemptCtx, stop := ctx, func() {}
		if slowAfter > 0 && attempt == 0 {
			// 在同一个工作者上重派未验证的慢区间，等待旧写入退出后才重试。
			attemptCtx, stop = context.WithTimeout(ctx, slowAfter)
		}
		sum, err := readRange(attemptCtx, client, raw, opts, identity, f, start, end)
		stop()
		if err == nil {
			return sum, nil
		}
		var status *HTTPStatusError
		var busy *rangeBusy
		wait := delay << min(attempt, 4)
		if errors.As(err, &busy) {
			backoff()
			wait = max(wait, busy.delay)
		}
		if ctx.Err() != nil || attempt >= retries || wait > 30*time.Second ||
			errors.Is(err, ErrInvalidContentRange) || errors.Is(err, ErrRangeMismatch) ||
			errors.Is(err, ErrOutputFailed) ||
			errors.As(err, &status) && status.Code != 429 && status.Code != 500 && status.Code != 502 && status.Code != 503 && status.Code != 504 {
			return sum, err
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return sum, ctx.Err()
		case <-timer.C:
		}
	}
}

func readRange(ctx context.Context, client *http.Client, raw string, opts DownloadOptions, identity rangeIdentity, f *os.File, start, end int64) ([32]byte, error) {
	var sum [32]byte
	resp, _, err := rangeReply(ctx, client, raw, opts, start, end, identity)
	if err != nil {
		return sum, err
	}
	defer resp.Body.Close()
	hash := sha256.New()
	dest := io.NewOffsetWriter(f, start)
	var read int64
	buf := make([]byte, 64<<10)
	for read < end-start {
		n, err := resp.Body.Read(buf[:min(int64(len(buf)), end-start-read)])
		if n > 0 {
			if _, werr := dest.Write(buf[:n]); werr != nil {
				return sum, fmt.Errorf("%w: %v", ErrOutputFailed, werr)
			}
			hash.Write(buf[:n])
			read += int64(n)
		}
		if err != nil {
			if errors.Is(err, io.EOF) && read == end-start {
				return [32]byte(hash.Sum(nil)), nil
			}
			return sum, fmt.Errorf("%w: %w", ErrIncompleteDownload, err)
		}
	}
	if n, err := io.Copy(io.Discard, io.LimitReader(resp.Body, 1)); n != 0 || err != nil {
		return sum, ErrIncompleteDownload
	}
	return [32]byte(hash.Sum(nil)), nil
}
