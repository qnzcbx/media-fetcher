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
	URLHash [32]byte
	ETag    string
	Size    int64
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
	identity := rangeIdentity{URLHash: sha256.Sum256([]byte(effectiveURL.String())), Size: size}
	if tags := resp.Header.Values("ETag"); len(tags) == 1 && strongETag(tags[0]) {
		identity.ETag = tags[0]
	}
	if expected.URLHash != ([32]byte{}) && (expected.URLHash != identity.URLHash || expected.ETag != identity.ETag) {
		return fail(ErrRangeMismatch)
	}
	return resp, identity, nil
}

func strongETag(tag string) bool {
	if len(tag) < 2 || len(tag) > 512 || tag[0] != '"' || tag[len(tag)-1] != '"' {
		return false
	}
	for i := 1; i < len(tag)-1; i++ {
		if b := tag[i]; b <= ' ' || b == '"' || b == 0x7f {
			return false
		}
	}
	return true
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

const maxCheckpointBytes = 4 << 20
const maxCheckpointPieces = 16 << 10

func validCheckpointChunk(size, chunk, maximum int64) bool {
	return size > 0 && chunk > 0 && chunk <= maximum && (size-1)/chunk < maxCheckpointPieces
}

func openRangeFile(final string, state *rangeCheckpoint, keep bool, maxChunk int64) (*os.File, string, error) {
	if !keep {
		f, err := os.CreateTemp(filepath.Dir(final), filepath.Base(final)+".part.")
		if err != nil {
			return nil, "", err
		}
		return f, f.Name(), nil
	}
	part := final + ".range-part"
	meta := final + ".range.json"
	if info, err := os.Lstat(meta); err == nil && info.Mode().IsRegular() && info.Size() <= maxCheckpointBytes {
		var saved rangeCheckpoint
		checkpoint, err := os.Open(meta)
		var raw []byte
		if err == nil {
			raw, err = io.ReadAll(io.LimitReader(checkpoint, maxCheckpointBytes+1))
			checkpoint.Close()
		}
		if err == nil && len(raw) <= maxCheckpointBytes && json.Unmarshal(raw, &saved) == nil &&
			saved.Identity == state.Identity && saved.Size == state.Size &&
			validCheckpointChunk(state.Size, saved.Chunk, maxChunk) && len(saved.Pieces) <= maxCheckpointPieces {
			freshChunk := state.Chunk
			state.Chunk = saved.Chunk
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
			state.Chunk = freshChunk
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
	data, err := json.Marshal(state)
	if err == nil && len(data) > maxCheckpointBytes {
		err = errors.New("下载检查点超过可恢复大小")
	}
	if err == nil {
		_, err = f.Write(data)
	}
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	return fsutil.PublishFile(f.Name(), path, fsutil.StrategyReplace)
}

func rangeChunkSize(size, maximum int64) int64 {
	switch {
	case size <= 64<<20:
		return min(maximum, 2<<20)
	case size <= 256<<20:
		return min(maximum, 4<<20)
	default:
		return min(maximum, 8<<20)
	}
}

func (d *Downloader) downloadChunked(ctx context.Context, client *http.Client, raw, final string, opts DownloadOptions) (string, error) {
	t := taskNetwork(ctx)
	connections, adaptive := MaxTaskConnections, true
	if t != nil {
		connections, adaptive = t.connections, t.adaptive
	}
	if opts.Connections > 0 {
		connections, adaptive = min(MaxTaskConnections, opts.Connections), opts.Adaptive
	}
	allowFallback := t != nil || opts.Connections > 0 || opts.Resume
	identity, err := probeRange(ctx, client, raw, opts)
	if err != nil {
		return d.rangeFallback(ctx, client, raw, final, opts, err, allowFallback)
	}
	if opts.MaxBytes > 0 && identity.Size > opts.MaxBytes {
		return "", ErrIncompleteDownload
	}
	opts.ExpectedSize = identity.Size
	if identity.ETag == "" {
		return d.downloadWholeRepresentation(ctx, client, raw, final, opts)
	}
	if identity.Size < 8<<20 {
		connections = 1
	}
	maxChunk := opts.ChunkSize
	for {
		chunk := rangeChunkSize(identity.Size, maxChunk)
		keep := opts.Resume && validCheckpointChunk(identity.Size, chunk, maxChunk)
		err := downloadRanges(ctx, client, raw, final, opts, identity, chunk, maxChunk, connections, adaptive, keep)
		var status *HTTPStatusError
		if errors.As(err, &status) && status.Code == http.StatusForbidden &&
			(connections > 1 || maxChunk > fallbackSmallChunk) && ctx.Err() == nil {
			maxChunk, connections = min(maxChunk, fallbackSmallChunk), 1
			continue
		}
		if err != nil {
			return d.rangeFallback(ctx, client, raw, final, opts, err, allowFallback)
		}
		return final, nil
	}
}

// 缺少强验证器时，只接受一次携带全部字节的响应。
func (d *Downloader) downloadWholeRepresentation(ctx context.Context, client *http.Client, raw, final string, opts DownloadOptions) (string, error) {
	path, err := d.downloadSingle(ctx, client, raw, final, opts)
	if err == nil || ctx.Err() != nil {
		return path, err
	}
	var status *HTTPStatusError
	tryFullRange := errors.Is(err, ErrIncompleteDownload)
	if errors.As(err, &status) {
		switch status.Code {
		case http.StatusBadRequest, http.StatusForbidden, http.StatusPartialContent, http.StatusRequestedRangeNotSatisfiable:
			tryFullRange = true
		}
	}
	if !tryFullRange {
		return "", err
	}
	opts.EnableRange, opts.HasRangeEnd = true, true
	opts.RangeStart, opts.RangeEnd = 0, opts.ExpectedSize-1
	return d.downloadSingle(ctx, client, raw, final, opts)
}

func (d *Downloader) rangeFallback(ctx context.Context, client *http.Client, raw, final string, opts DownloadOptions, err error, allow bool) (string, error) {
	if allow && ctx.Err() == nil && (errors.Is(err, errRangeUnsupported) || errors.Is(err, ErrInvalidContentRange) || errors.Is(err, ErrRangeMismatch)) {
		return d.downloadSingle(ctx, client, raw, final, opts)
	}
	return "", err
}

func downloadRanges(ctx context.Context, client *http.Client, raw, final string, opts DownloadOptions, identity rangeIdentity, chunk, maxChunk int64, connections int, adaptive, keep bool) error {
	fingerprint := sha256.New()
	fingerprint.Write(identity.URLHash[:])
	io.WriteString(fingerprint, identity.ETag)
	state := rangeCheckpoint{Identity: [32]byte(fingerprint.Sum(nil)), Size: identity.Size, Chunk: chunk, Pieces: make(map[int64]rangePiece)}
	f, part, err := openRangeFile(final, &state, keep, maxChunk)
	if err != nil {
		return err
	}
	if !keep {
		defer os.Remove(part)
	}
	defer f.Close()
	size := identity.Size
	chunk = state.Chunk
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if info.Size() != size {
		if err := f.Truncate(size); err != nil {
			return err
		}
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
	dirty := false
	lastSave := time.Now()
	save := func() error {
		if !keep || !dirty {
			return nil
		}
		began := time.Now()
		err := saveRangeCheckpoint(f, final+".range.json", &state)
		if opts.onCheckpoint != nil {
			opts.onCheckpoint(time.Since(began))
		}
		if err != nil {
			return err
		}
		dirty, lastSave = false, time.Now()
		return nil
	}
	workCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	var mu sync.Mutex
	var next int64
	var firstErr error
	var wg sync.WaitGroup
	workers, target := connections, connections
	tune := adaptive && connections > 1
	if tune {
		workers, target = 1, 1
	}
	var windowStart time.Time
	var windowBytes int64
	var samples int
	var previousRate float64
	var worker func()
	worker = func() {
		for {
			mu.Lock()
			if workers > target {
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
			if windowStart.IsZero() {
				windowStart = time.Now()
			}
			mu.Unlock()
			sum, err := readRangeWithRetry(workCtx, client, raw, opts, identity, f, start, end, func() {
				mu.Lock()
				if adaptive {
					target, tune = 1, false
				}
				mu.Unlock()
			})
			mu.Lock()
			if err == nil {
				if keep {
					state.Pieces[start] = rangePiece{Start: start, End: end, Sum: sum}
					dirty = true
				}
				confirmed += end - start
				report()
				if keep && time.Since(lastSave) >= 2*time.Second {
					err = save()
				}
				windowBytes += end - start
				samples++
				t := taskNetwork(ctx)
				limited := t != nil && (t.rate.rate.Load() > 0 || t.b.global.rate.Load() > 0)
				if tune && !limited && err == nil && samples >= 2*target && size-next >= chunk {
					// 比较各工作者数量下文件实际完成的总吞吐量。
					rate := float64(windowBytes) / time.Since(windowStart).Seconds()
					switch {
					case target > 1 && rate < previousRate*1.1:
						target--
						tune = false
					case target < connections:
						previousRate = rate
						target++
						workers++
						wg.Go(worker)
					default:
						tune = false
					}
					windowStart, windowBytes, samples = time.Now(), 0, 0
				}
				if limited {
					windowStart, windowBytes, samples = time.Now(), 0, 0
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
	if keep {
		return publishSyncedPartFile(ctx, f, part, final)
	}
	return finalizePartFile(ctx, f, part, final)
}

func readRangeWithRetry(ctx context.Context, client *http.Client, raw string, opts DownloadOptions, identity rangeIdentity, f *os.File, start, end int64, backoff func()) ([32]byte, error) {
	retries, delay := opts.MaxRetries, opts.RetryDelay
	if retries <= 0 {
		retries = defaultChunkRetries
	}
	if delay <= 0 {
		delay = defaultRetryBaseDelay
	}
	for attempt := 0; ; attempt++ {
		sum, err := readRange(ctx, client, raw, opts, identity, f, start, end)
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
