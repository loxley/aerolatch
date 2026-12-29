package provider

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"aerolatch/internal/flight"
)

const (
	airportCacheSchemaVersion    = 1
	airportCacheFileName         = "airports.cache"
	airportCacheTempPattern      = ".airports-cache-*.tmp"
	airportCacheTempPrefix       = ".airports-cache-"
	airportCacheTempSuffix       = ".tmp"
	airportCacheDefaultTTL       = 24 * time.Hour
	airportCacheDefaultStale     = 7 * 24 * time.Hour
	airportCacheStaleTempAge     = 24 * time.Hour
	airportCacheDefaultMaxBytes  = int64(64 << 20)
	airportCacheDefaultMetadata  = 16 << 10
	airportCacheDefaultValidator = 4 << 10
	airportCachePayloadTooLarge  = "OurAirports: airport dataset exceeds 64 MiB"
)

var (
	userCacheDir       = os.UserCacheDir
	renameAirportCache = os.Rename
)

// AirportCacheOptions configures a per-invocation OurAirports cache. Zero
// values use the production location, clock, TTL, limits, and warning behavior.
// Dir is the cache directory containing airports.cache; an empty Dir resolves
// os.UserCacheDir()/aerolatch/ourairports. If the user cache directory cannot
// be resolved, the cache degrades to network-only operation.
type AirportCacheOptions struct {
	Dir               string
	Now               func() time.Time
	TTL               time.Duration
	StaleLimit        time.Duration
	MaxPayloadBytes   int64
	MaxMetadataBytes  int
	MaxValidatorBytes int
	Warn              func(string)
	NoCache           bool
	Refresh           bool
}

// AirportCache owns one invocation's in-memory parsed airport index and
// optional persistent OurAirports reference-data cache. It is safe for
// concurrent use.
type AirportCache struct {
	dir          string
	now          func() time.Time
	ttl          time.Duration
	staleLimit   time.Duration
	maxPayload   int64
	maxMetadata  int
	maxValidator int
	warn         func(string)
	noCache      bool
	refresh      bool

	mu        sync.Mutex
	loading   bool
	done      chan struct{}
	attempted bool
	dataset   *airportDataset
	resultErr error
	warnOnce  sync.Once
}

type airportCacheMetadata struct {
	SchemaVersion int    `json:"schema"`
	SourceURL     string `json:"source_url"`
	FetchedAt     string `json:"fetched_at"`
	ValidatedAt   string `json:"validated_at"`
	ETag          string `json:"etag,omitempty"`
	LastModified  string `json:"last_modified,omitempty"`
	PayloadBytes  int64  `json:"payload_bytes"`
	PayloadSHA256 string `json:"payload_sha256"`
}

type airportDataset struct {
	byIATA      map[string][]airportRecord
	byICAO      map[string][]airportRecord
	metadata    airportCacheMetadata
	validatedAt time.Time
	payload     []byte
}

type airportCacheReadStatus int

const (
	airportCacheReadMiss airportCacheReadStatus = iota
	airportCacheReadHit
	airportCacheReadInvalid
	airportCacheReadError
)

func (d *airportDataset) lookup(code string) (*flight.Airport, error) {
	var rows []airportRecord
	if len(code) == 3 {
		rows = d.byIATA[code]
	} else {
		rows = d.byICAO[code]
	}
	if len(rows) == 0 {
		return nil, fmt.Errorf("OurAirports: airport %s not found", code)
	}
	match, err := rows[0].parse(code)
	if err != nil {
		return nil, err
	}
	if len(rows) > 1 {
		return nil, fmt.Errorf("OurAirports: airport code %s is ambiguous", code)
	}
	return match, nil
}

// NewAirportCache constructs an opaque per-invocation cache. Construction does
// no filesystem or network I/O.
func NewAirportCache(options AirportCacheOptions) *AirportCache {
	ttl := options.TTL
	if ttl <= 0 {
		ttl = airportCacheDefaultTTL
	}
	staleLimit := options.StaleLimit
	if staleLimit <= 0 {
		staleLimit = airportCacheDefaultStale
	}
	maxPayload := options.MaxPayloadBytes
	if maxPayload <= 0 {
		maxPayload = airportCacheDefaultMaxBytes
	}
	maxMetadata := options.MaxMetadataBytes
	if maxMetadata <= 0 {
		maxMetadata = airportCacheDefaultMetadata
	}
	maxValidator := options.MaxValidatorBytes
	if maxValidator <= 0 {
		maxValidator = airportCacheDefaultValidator
	}
	now := options.Now
	if now == nil {
		now = time.Now
	}
	dir := options.Dir
	if dir != "" {
		dir = filepath.Clean(dir)
	}
	return &AirportCache{
		dir: dir, now: now, ttl: ttl, staleLimit: staleLimit,
		maxPayload: maxPayload, maxMetadata: maxMetadata, maxValidator: maxValidator,
		warn: options.Warn, noCache: options.NoCache, refresh: options.Refresh,
	}
}

func validateAppOwnedCacheDirectory(path string) string {
	if path == "" {
		return "cache directory unavailable"
	}
	info, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ""
		}
		return "cache directory unavailable"
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return "cache directory is a symlink"
	}
	if !info.IsDir() {
		return "cache directory is not a directory"
	}
	return ""
}

// resolveCacheDirectory validates the application-owned cache directory.
// A user/platform cache root (default os.UserCacheDir) and explicit ancestors
// may be symlinks; the app-owned components below them must be real dirs.
func (c *AirportCache) resolveCacheDirectory() (string, string) {
	if c.noCache {
		return "", ""
	}
	if c.dir != "" {
		dir := filepath.Clean(c.dir)
		if reason := validateAppOwnedCacheDirectory(dir); reason != "" {
			return "", reason
		}
		return dir, ""
	}
	root, err := userCacheDir()
	if err != nil || strings.TrimSpace(root) == "" {
		return "", "cache directory unavailable"
	}
	base := filepath.Join(root, "aerolatch")
	if reason := validateAppOwnedCacheDirectory(base); reason != "" {
		return "", reason
	}
	dir := filepath.Join(base, "ourairports")
	if reason := validateAppOwnedCacheDirectory(dir); reason != "" {
		return "", reason
	}
	return dir, ""
}

func (c *AirportCache) lookup(ctx context.Context, client *http.Client, sourceURL, code string) (*flight.Airport, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("OurAirports: %w", err)
	}
	dataset, err := c.ensure(ctx, client, sourceURL)
	if err != nil {
		return nil, err
	}
	return dataset.lookup(code)
}

func (c *AirportCache) ensure(ctx context.Context, client *http.Client, sourceURL string) (*airportDataset, error) {
	for {
		c.mu.Lock()
		if c.attempted {
			dataset, err := c.dataset, c.resultErr
			c.mu.Unlock()
			return dataset, err
		}
		if c.loading {
			done := c.done
			c.mu.Unlock()
			select {
			case <-done:
				if err := ctx.Err(); err != nil {
					return nil, fmt.Errorf("OurAirports: %w", err)
				}
				continue
			case <-ctx.Done():
				return nil, fmt.Errorf("OurAirports: %w", ctx.Err())
			}
		}
		c.loading = true
		done := make(chan struct{})
		c.done = done
		c.mu.Unlock()

		dataset, err := c.load(ctx, client, sourceURL)

		c.mu.Lock()
		c.loading = false
		// Do not permanently poison an invocation when caller cancellation
		// interrupts the shared attempt; completed failures are not retried.
		if err == nil || ctx.Err() == nil {
			c.dataset, c.resultErr, c.attempted = dataset, err, true
		}
		close(done)
		c.mu.Unlock()
		if err == nil || ctx.Err() == nil {
			return dataset, err
		}
		return nil, err
	}
}

func (c *AirportCache) load(ctx context.Context, client *http.Client, sourceURL string) (*airportDataset, error) {
	now := c.now().UTC()
	cachePath := ""
	var cached *airportDataset
	dir, warning := c.resolveCacheDirectory()
	if warning != "" {
		c.emitDegradationWarning(warning)
	}
	if dir != "" {
		cachePath = filepath.Join(dir, airportCacheFileName)
		c.cleanupStaleTemps(dir, now)
		dataset, status := c.readCache(cachePath, sourceURL, now)
		if status == airportCacheReadError {
			c.emitDegradationWarning("cache read failed")
		}
		if status == airportCacheReadHit {
			cached = dataset
			if !c.refresh && now.Sub(dataset.validatedAt) < c.ttl {
				return dataset, nil
			}
		}
	}
	dataset, err := c.refreshCache(ctx, client, sourceURL, cached, cachePath)
	if err == nil {
		return dataset, nil
	}
	if ctx.Err() != nil {
		return nil, err
	}
	fallbackNow := c.now().UTC()
	if cached != nil && fallbackNow.Sub(cached.validatedAt) <= c.staleLimit {
		c.emitStaleWarning(cached, fallbackNow, err)
		return cached, nil
	}
	return nil, err
}

func parseAirportIndex(payload []byte, maxPayload int64) (*airportDataset, error) {
	if int64(len(payload)) > maxPayload {
		return nil, errors.New(airportCachePayloadTooLarge)
	}
	if !utf8.Valid(payload) {
		return nil, errors.New("OurAirports: invalid CSV: invalid UTF-8")
	}
	reader := csv.NewReader(bytes.NewReader(payload))
	header, err := reader.Read()
	if err != nil {
		return nil, fmt.Errorf("OurAirports: read CSV header: %w", err)
	}
	columns, err := airportCSVColumns(header)
	if err != nil {
		return nil, err
	}
	dataset := &airportDataset{
		byIATA:  make(map[string][]airportRecord),
		byICAO:  make(map[string][]airportRecord),
		payload: payload,
	}
	for {
		row, err := reader.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("OurAirports: invalid CSV: %w", err)
		}
		if strings.TrimSpace(row[columns["type"]]) == "closed" {
			continue
		}
		record := airportRecordFromRow(row, columns)
		if record.iata != "" {
			dataset.byIATA[record.iata] = append(dataset.byIATA[record.iata], record)
		}
		if record.icao != "" {
			dataset.byICAO[record.icao] = append(dataset.byICAO[record.icao], record)
		}
	}
	return dataset, nil
}

func (c *AirportCache) readCache(path, sourceURL string, now time.Time) (*airportDataset, airportCacheReadStatus) {
	info, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, airportCacheReadMiss
		}
		return nil, airportCacheReadError
	}
	if info.Mode()&os.ModeSymlink != 0 {
		removeInvalidAirportCache(path)
		return nil, airportCacheReadInvalid
	}
	if !info.Mode().IsRegular() {
		return nil, airportCacheReadInvalid
	}
	maxTotal := int64(c.maxMetadata) + c.maxPayload
	if info.Size() > maxTotal {
		removeInvalidAirportCache(path)
		return nil, airportCacheReadInvalid
	}
	file, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, airportCacheReadMiss
		}
		return nil, airportCacheReadError
	}
	closed := false
	closeFile := func() {
		if closed {
			return
		}
		closed = true
		_ = file.Close()
	}
	defer closeFile()
	// Close the handle before best-effort removal: Windows rejects removing an
	// open file with a sharing violation.
	removeAfterClose := func() (*airportDataset, airportCacheReadStatus) {
		closeFile()
		removeInvalidAirportCache(path)
		return nil, airportCacheReadInvalid
	}
	stat, err := file.Stat()
	if err != nil {
		return nil, airportCacheReadError
	}
	if !os.SameFile(info, stat) {
		return nil, airportCacheReadError
	}
	if !stat.Mode().IsRegular() || stat.Size() > maxTotal {
		if stat.Mode().IsRegular() {
			return removeAfterClose()
		}
		return nil, airportCacheReadInvalid
	}
	data, err := io.ReadAll(io.LimitReader(file, maxTotal+1))
	if err != nil {
		return nil, airportCacheReadError
	}
	if int64(len(data)) > maxTotal {
		return removeAfterClose()
	}
	newline := bytes.IndexByte(data, '\n')
	if newline <= 0 || newline+1 > c.maxMetadata {
		return removeAfterClose()
	}
	payload := data[newline+1:]
	if int64(len(payload)) > c.maxPayload {
		return removeAfterClose()
	}
	metadata, validatedAt, err := c.parseCacheMetadata(data[:newline], sourceURL, now)
	if err != nil {
		return removeAfterClose()
	}
	if metadata.PayloadBytes != int64(len(payload)) || metadata.PayloadSHA256 != sha256Hex(payload) {
		return removeAfterClose()
	}
	dataset, err := parseAirportIndex(payload, c.maxPayload)
	if err != nil {
		return removeAfterClose()
	}
	dataset.metadata = metadata
	dataset.validatedAt = validatedAt
	return dataset, airportCacheReadHit
}

func removeInvalidAirportCache(path string) {
	info, err := os.Lstat(path)
	if err != nil {
		return
	}
	if info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
		_ = os.Remove(path)
	}
}

func (c *AirportCache) parseCacheMetadata(data []byte, sourceURL string, now time.Time) (airportCacheMetadata, time.Time, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var metadata airportCacheMetadata
	if err := decoder.Decode(&metadata); err != nil {
		return airportCacheMetadata{}, time.Time{}, err
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return airportCacheMetadata{}, time.Time{}, errors.New("OurAirports: invalid cache metadata trailing content")
	}
	if metadata.SchemaVersion != airportCacheSchemaVersion {
		return airportCacheMetadata{}, time.Time{}, errors.New("OurAirports: unsupported cache schema")
	}
	if metadata.SourceURL != sourceURL {
		return airportCacheMetadata{}, time.Time{}, errors.New("OurAirports: cache source URL mismatch")
	}
	if metadata.PayloadBytes < 0 || metadata.PayloadBytes > c.maxPayload {
		return airportCacheMetadata{}, time.Time{}, errors.New("OurAirports: invalid cache payload size")
	}
	if len(metadata.PayloadSHA256) != 64 || strings.ToLower(metadata.PayloadSHA256) != metadata.PayloadSHA256 {
		return airportCacheMetadata{}, time.Time{}, errors.New("OurAirports: invalid cache payload hash")
	}
	if _, err := hex.DecodeString(metadata.PayloadSHA256); err != nil {
		return airportCacheMetadata{}, time.Time{}, errors.New("OurAirports: invalid cache payload hash")
	}
	if metadata.ETag != "" && !validAirportCacheValidator(metadata.ETag, c.maxValidator) {
		return airportCacheMetadata{}, time.Time{}, errors.New("OurAirports: invalid cache ETag")
	}
	if metadata.LastModified != "" && !validAirportCacheValidator(metadata.LastModified, c.maxValidator) {
		return airportCacheMetadata{}, time.Time{}, errors.New("OurAirports: invalid cache Last-Modified")
	}
	fetchedAt, err := parseAirportCacheTime(metadata.FetchedAt, now)
	if err != nil {
		return airportCacheMetadata{}, time.Time{}, err
	}
	validatedAt, err := parseAirportCacheTime(metadata.ValidatedAt, now)
	if err != nil {
		return airportCacheMetadata{}, time.Time{}, err
	}
	if validatedAt.Before(fetchedAt) {
		return airportCacheMetadata{}, time.Time{}, errors.New("OurAirports: cache validation predates fetch")
	}
	return metadata, validatedAt, nil
}

func parseAirportCacheTime(value string, now time.Time) (time.Time, error) {
	parsed, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return time.Time{}, errors.New("OurAirports: invalid cache timestamp")
	}
	_, offset := parsed.Zone()
	if offset != 0 {
		return time.Time{}, errors.New("OurAirports: cache timestamp must be UTC")
	}
	parsed = parsed.UTC()
	if parsed.After(now) {
		return time.Time{}, errors.New("OurAirports: future cache timestamp")
	}
	return parsed, nil
}

func validAirportCacheValidator(value string, max int) bool {
	if len(value) > max {
		return false
	}
	for _, r := range value {
		if r == '\r' || r == '\n' || unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return false
		}
	}
	return true
}

func airportCacheValidator(value string, max int) string {
	if value == "" || !validAirportCacheValidator(value, max) {
		return ""
	}
	return value
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func (c *AirportCache) refreshCache(ctx context.Context, client *http.Client, sourceURL string, cached *airportDataset, cachePath string) (*airportDataset, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, sourceURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "text/csv")
	req.Header.Set("User-Agent", "aerolatch-cli/0.1")
	if cached != nil && !c.noCache {
		if cached.metadata.ETag != "" {
			req.Header.Set("If-None-Match", cached.metadata.ETag)
		}
		if cached.metadata.LastModified != "" {
			req.Header.Set("If-Modified-Since", cached.metadata.LastModified)
		}
	}
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("OurAirports: %w", err)
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusNotModified:
		if cached == nil {
			return nil, &HTTPError{Service: "OurAirports", StatusCode: resp.StatusCode, RetryAfter: parseRetryAfter(resp.Header.Get("Retry-After"), time.Now())}
		}
		validatedAt := c.now().UTC()
		metadata := cached.metadata
		metadata.ValidatedAt = validatedAt.Format(time.RFC3339)
		if etag := airportCacheValidator(resp.Header.Get("ETag"), c.maxValidator); etag != "" {
			metadata.ETag = etag
		}
		if modified := airportCacheValidator(resp.Header.Get("Last-Modified"), c.maxValidator); modified != "" {
			metadata.LastModified = modified
		}
		updated := *cached
		updated.metadata = metadata
		updated.validatedAt = validatedAt
		c.persistCache(cachePath, metadata, cached.payload)
		return &updated, nil
	case http.StatusOK:
		payload, err := readAirportCachePayload(resp.Body, c.maxPayload)
		if err != nil {
			return nil, err
		}
		dataset, err := parseAirportIndex(payload, c.maxPayload)
		if err != nil {
			return nil, err
		}
		fetchedAt := c.now().UTC()
		metadata := airportCacheMetadata{
			SchemaVersion: airportCacheSchemaVersion,
			SourceURL:     sourceURL,
			FetchedAt:     fetchedAt.Format(time.RFC3339),
			ValidatedAt:   fetchedAt.Format(time.RFC3339),
			ETag:          airportCacheValidator(resp.Header.Get("ETag"), c.maxValidator),
			LastModified:  airportCacheValidator(resp.Header.Get("Last-Modified"), c.maxValidator),
			PayloadBytes:  int64(len(payload)),
			PayloadSHA256: sha256Hex(payload),
		}
		dataset.metadata = metadata
		dataset.validatedAt = fetchedAt
		c.persistCache(cachePath, metadata, payload)
		return dataset, nil
	default:
		return nil, &HTTPError{Service: "OurAirports", StatusCode: resp.StatusCode, RetryAfter: parseRetryAfter(resp.Header.Get("Retry-After"), time.Now())}
	}
}

func readAirportCachePayload(body io.Reader, maxPayload int64) ([]byte, error) {
	if maxPayload < 1 {
		maxPayload = 1
	}
	data, err := io.ReadAll(io.LimitReader(body, maxPayload+1))
	if err != nil {
		return nil, fmt.Errorf("OurAirports: read response: %w", err)
	}
	if int64(len(data)) > maxPayload {
		return nil, errors.New(airportCachePayloadTooLarge)
	}
	return data, nil
}

func (c *AirportCache) emitWarning(message string) {
	if c.warn == nil {
		return
	}
	c.warnOnce.Do(func() {
		c.warn(message)
	})
}

func (c *AirportCache) emitDegradationWarning(reason string) {
	message := "OurAirports: warning: persistent airport cache degraded: " + sanitizeAirportWarning(errors.New(reason))
	c.emitWarning(message)
}

func (c *AirportCache) emitStaleWarning(cached *airportDataset, now time.Time, refreshErr error) {
	kind := "cached"
	if now.Sub(cached.validatedAt) >= c.ttl {
		kind = "stale cached"
	}
	message := fmt.Sprintf("OurAirports: warning: using %s airport data (last validated %s; refresh failed: %s)",
		kind, cached.validatedAt.UTC().Format(time.RFC3339), sanitizeAirportWarning(refreshErr))
	c.emitWarning(message)
}

func sanitizeAirportWarning(err error) string {
	text := "unknown error"
	if err != nil {
		text = err.Error()
	}
	var b strings.Builder
	for _, r := range text {
		switch {
		case r == '\n' || r == '\r' || r == '\t':
			b.WriteByte(' ')
		case r < 0x20 || r == 0x7f || unicode.IsControl(r) || unicode.Is(unicode.Cf, r):
			b.WriteByte(' ')
		case r > 0x7e:
			b.WriteByte('?')
		default:
			b.WriteRune(r)
		}
	}
	text = strings.Join(strings.Fields(b.String()), " ")
	if text == "" {
		text = "unknown error"
	}
	const limit = 240
	if len(text) > limit {
		text = strings.TrimSpace(text[:limit]) + "..."
	}
	return text
}

func (c *AirportCache) persistCache(path string, metadata airportCacheMetadata, payload []byte) {
	if path == "" || c.noCache {
		return
	}
	if err := c.writeCache(path, metadata, payload); err != nil {
		c.emitDegradationWarning("cache write failed")
	}
}

func (c *AirportCache) validateWriteCachePath(path string) error {
	dir, warning := c.resolveCacheDirectory()
	if warning != "" {
		return errors.New(warning)
	}
	if dir == "" || filepath.Clean(path) != filepath.Join(dir, airportCacheFileName) {
		return errors.New("cache directory unavailable")
	}
	return nil
}

func (c *AirportCache) writeCache(path string, metadata airportCacheMetadata, payload []byte) error {
	metaBytes, err := json.Marshal(metadata)
	if err != nil {
		return err
	}
	if len(metaBytes)+1 > c.maxMetadata || int64(len(payload)) > c.maxPayload {
		return errors.New("OurAirports: cache entry exceeds limits")
	}
	if int64(len(metaBytes))+1+int64(len(payload)) > int64(c.maxMetadata)+c.maxPayload {
		return errors.New("OurAirports: cache entry exceeds limits")
	}
	if err := c.validateWriteCachePath(path); err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := c.validateWriteCachePath(path); err != nil {
		return err
	}
	c.cleanupStaleTemps(dir, c.now().UTC())
	temp, err := os.CreateTemp(dir, airportCacheTempPattern)
	if err != nil {
		return err
	}
	tempPath := temp.Name()
	renamed := false
	defer func() {
		if !renamed {
			_ = temp.Close()
			_ = os.Remove(tempPath)
		}
	}()
	if err := temp.Chmod(0o600); err != nil {
		return err
	}
	if info, err := os.Lstat(tempPath); err != nil || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return errors.New("OurAirports: cache temp path is not a regular file")
	}
	if _, err := temp.Write(metaBytes); err != nil {
		return err
	}
	if _, err := temp.Write([]byte{'\n'}); err != nil {
		return err
	}
	if _, err := temp.Write(payload); err != nil {
		return err
	}
	if err := temp.Sync(); err != nil {
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	if info, err := os.Lstat(path); err == nil {
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return errors.New("OurAirports: cache path is not a regular file")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if info, err := os.Lstat(tempPath); err != nil || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return errors.New("OurAirports: cache temp path is not a regular file")
	}
	if err := renameAirportCache(tempPath, path); err != nil {
		return err
	}
	renamed = true
	if runtime.GOOS != "windows" {
		if dirFile, err := os.Open(dir); err == nil {
			_ = dirFile.Sync()
			_ = dirFile.Close()
		}
	}
	return nil
}

func (c *AirportCache) cleanupStaleTemps(dir string, now time.Time) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasPrefix(name, airportCacheTempPrefix) || !strings.HasSuffix(name, airportCacheTempSuffix) {
			continue
		}
		path := filepath.Join(dir, name)
		info, err := os.Lstat(path)
		if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			continue
		}
		if now.Sub(info.ModTime()) <= airportCacheStaleTempAge {
			continue
		}
		_ = os.Remove(path)
	}
}
