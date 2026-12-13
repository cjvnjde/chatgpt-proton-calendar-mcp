package calendar

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"
)

type listKey struct {
	Calendar, Start, End, Query string
	Timing                      bool
}

// At most one bounded snapshot per service, only for multipage results.
// A new first page always fetches current data. The fingerprint also lets
// short-lived stdio processes reject a changed window after a fresh read.
type listSnapshot struct {
	key         listKey
	rows        []Event
	fingerprint string
	until       time.Time
	timer       *time.Timer
}

func (e Event) TimingFields() Event {
	status := strings.ToUpper(e.Status)
	switch status {
	case "", "CONFIRMED", "TENTATIVE", "CANCELLED":
	default:
		status = "UNKNOWN"
	}
	return Event{Start: e.Start, End: e.End, AllDay: e.AllDay, Timezone: e.Timezone, Status: status, Verified: e.Verified}
}

func (p *listSnapshot) token(offset int) string {
	sum := sha256.Sum256([]byte(p.fingerprint + ":" + strconv.Itoa(offset)))
	return hex.EncodeToString(sum[:])
}

func (p *listSnapshot) slice(in ListInput) ListResult {
	total := len(p.rows)
	start := min(in.Offset, total)
	end := min(start+in.Limit, total)
	out := ListResult{Events: p.rows[start:end:end], Total: total, HasMore: end < total, NextOffset: end}
	if out.HasMore {
		out.Snapshot = p.token(end)
	}
	return out
}

// Caller holds s.mu. Hash each row separately so large windows do not need
// a second full-size serialized copy in memory.
func (s *Service) paginate(in ListInput, key listKey, rows []Event) (ListResult, error) {
	p := &listSnapshot{key: key, rows: rows}
	if in.Snapshot == "" && in.Offset+in.Limit >= len(rows) {
		return p.slice(in), nil
	}
	h := sha256.New()
	header, err := json.Marshal(key)
	if err != nil {
		return ListResult{}, err
	}
	h.Write(header)
	size := len(header)
	for i := range rows {
		b, err := json.Marshal(&rows[i])
		if err != nil {
			return ListResult{}, err
		}
		h.Write(b)
		size += len(b)
	}
	p.fingerprint = hex.EncodeToString(h.Sum(nil))
	if in.Snapshot != "" && in.Snapshot != p.token(in.Offset) {
		return ListResult{}, errors.New("calendar window changed; discard earlier pages and restart at offset zero")
	}
	result := p.slice(in)
	if result.HasMore && size <= 2<<20 {
		const lifetime = 90 * time.Second
		p.until = time.Now().Add(lifetime)
		if s.page != nil {
			s.page.timer.Stop()
		}
		s.page = p
		p.timer = time.AfterFunc(lifetime, func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			if s.page == p {
				s.page = nil
			}
		})
	}
	return result, nil
}
