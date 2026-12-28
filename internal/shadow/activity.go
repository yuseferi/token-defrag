package shadow

import (
	"bufio"
	"encoding/json"
	"errors"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/yuseferi/token-defrag/internal/rules"
)

// ActivityIndex retains hourly totals and at most 50 recent observations per
// file. No user-controlled identifiers or free-form ledger text leave here.
type ActivityIndex struct {
	mu              sync.Mutex
	requests, hooks cursor
}

type cursor struct {
	info     os.FileInfo
	offset   int64
	boundary uint32
	series   timeSeries
	recent   []Observation
	last     map[string]time.Time
}

type Observation struct {
	Time         time.Time `json:"time"`
	Integration  string    `json:"integration"`
	Outcome      string    `json:"outcome"`
	Tokens       int64     `json:"tokens"`
	Milliseconds float64   `json:"ms"`
}

type Activity struct {
	Buckets []ActivityBucket     `json:"buckets"`
	Recent  []Observation        `json:"recent"`
	Last    map[string]time.Time `json:"last"`
}

func (c *cursor) accept(data []byte, hook bool, now time.Time) {
	var o Observation
	if hook {
		e, ok := decodeHook(data)
		if !ok || e.Time.After(now) {
			return
		}
		c.series.bucket(e.Time).ClaudeHook.add(e)
		o = Observation{e.Time, "claude-hook", "unchanged", e.Before - e.After, float64(e.Micros) / 1000}
		switch {
		case e.Failed:
			o.Outcome = "failed"
			o.Tokens = 0
		case !e.Live:
			o.Outcome = "shadow"
		case o.Tokens > 0:
			o.Outcome = "returned"
		}
	} else {
		var r Record
		if json.Unmarshal(data, &r) != nil || r.Version < 0 || r.Version > 1 || r.Time.IsZero() || r.Time.After(now) || r.PlanMS < 0 || r.Saved < 0 {
			return
		}
		switch r.Agent {
		case "opencode", "claude", "pi":
		default:
			return
		}
		c.series.add(r)
		o = Observation{r.Time, r.Agent, "unapplied", r.Saved, r.PlanMS}
		switch {
		case r.Fallback || r.Error != "":
			o.Outcome = "failed"
			o.Tokens = 0
		case r.Live:
			o.Outcome = "rewritten"
			b := c.series.bucket(r.Time)
			if r.Priced && r.Baseline != nil && r.Usage != nil {
				b.Priced++
				b.Savings += r.BeforeUSD - r.AfterUSD
			}
			if b.Rules == nil {
				b.Rules = map[string]int64{}
			}
			for k, n := range r.Rules {
				if n > 0 && slices.Contains(rules.Names(), k) {
					b.Rules[k] += n
				}
			}
		case r.Saved == 0:
			o.Outcome = "unchanged"
		}
	}
	if o.Time.After(c.last[o.Integration]) {
		c.last[o.Integration] = o.Time
	}
	// Records are stamped before the provider call, but written after it.
	// A slower call must not displace a more recent observation.
	if len(c.recent) == 50 && o.Time.Before(c.recent[0].Time) {
		return
	}
	i := sort.Search(len(c.recent), func(i int) bool { return c.recent[i].Time.After(o.Time) })
	c.recent = slices.Insert(c.recent, i, o)
	if len(c.recent) > 50 {
		c.recent = c.recent[1:]
	}
}

// A file truncated and refilled between refreshes may still have the same
// inode and a larger size. Sample the previous read boundary before appending.
func boundary(f *os.File, offset int64) (uint32, error) {
	var buf [4096]byte
	n := min(offset, int64(len(buf)))
	if _, err := f.ReadAt(buf[:n], offset-n); err != nil {
		return 0, err
	}
	return crc32.ChecksumIEEE(buf[:n]), nil
}

func (c *cursor) refresh(path string, hook bool, now time.Time) error {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		*c = cursor{}
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return os.ErrInvalid
	}
	if c.info == nil || !os.SameFile(c.info, info) || info.Size() < c.info.Size() || (info.Size() == c.info.Size() && !info.ModTime().Equal(c.info.ModTime())) {
		*c = cursor{series: timeSeries{buckets: map[time.Time]*ActivityBucket{}}, last: map[string]time.Time{}}
	}
	c.info = info
	if c.offset == info.Size() {
		return nil
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	if c.offset > 0 {
		checksum, err := boundary(f, c.offset)
		if err != nil {
			return err
		}
		if checksum != c.boundary {
			*c = cursor{info: info, series: timeSeries{buckets: map[time.Time]*ActivityBucket{}}, last: map[string]time.Time{}}
		}
	}
	// Stop at the snapshot boundary. Retry a partially appended line next time.
	reader := bufio.NewReaderSize(io.NewSectionReader(f, c.offset, info.Size()-c.offset), 64<<10)
	var line []byte
	var size int64
	for {
		part, err := reader.ReadSlice('\n')
		size += int64(len(part))
		if size <= 4<<20 {
			line = append(line, part...)
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if errors.Is(err, io.EOF) {
			c.boundary, err = boundary(f, c.offset)
			return err
		}
		if err != nil {
			return err
		}
		if size <= 4<<20 {
			c.accept(line, hook, now)
		}
		c.offset += size
		size = 0
		line = line[:0]
	}
}

// Snapshot returns complete UTC buckets from the selected start, including
// the current partial hour. Indexes are scoped to one dashboard process.
func (idx *ActivityIndex) Snapshot(home string, since time.Time) (Activity, error) {
	idx.mu.Lock()
	defer idx.mu.Unlock()
	dir := filepath.Join(home, "stats")
	if err := idx.requests.refresh(filepath.Join(dir, "ledger.jsonl"), false, time.Now()); err != nil {
		return Activity{}, err
	}
	if err := idx.hooks.refresh(filepath.Join(dir, hookLedger), true, time.Now()); err != nil {
		return Activity{}, err
	}
	result := Activity{Buckets: []ActivityBucket{}, Recent: []Observation{}, Last: map[string]time.Time{}}
	merged := map[time.Time]ActivityBucket{}
	for _, c := range []*cursor{&idx.requests, &idx.hooks} {
		for k, t := range c.last {
			result.Last[k] = t
		}
		for key, b := range c.series.buckets {
			if key.Before(since) {
				continue
			}
			if c == &idx.requests {
				v := *b
				v.Rules = make(map[string]int64, len(b.Rules))
				for k, n := range b.Rules {
					v.Rules[k] = n
				}
				merged[key] = v
			} else {
				v := merged[key]
				v.Start = key
				v.ClaudeHook = b.ClaudeHook
				merged[key] = v
			}
		}
		for _, o := range c.recent {
			if !o.Time.Before(since) {
				result.Recent = append(result.Recent, o)
			}
		}
	}
	for _, b := range merged {
		result.Buckets = append(result.Buckets, b)
	}
	sort.Slice(result.Buckets, func(i, j int) bool { return result.Buckets[i].Start.Before(result.Buckets[j].Start) })
	sort.Slice(result.Recent, func(i, j int) bool { return result.Recent[i].Time.After(result.Recent[j].Time) })
	result.Recent = result.Recent[:min(50, len(result.Recent))]
	return result, nil
}
