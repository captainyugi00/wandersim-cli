package commands

import (
	"cmp"
	"slices"
	"strings"
)

// Hit is a command matching a palette query.
type Hit struct {
	Spec  Spec
	Score int
}

// Scoring weights: a match at the start of the name counts most, then
// runs of consecutive letters; gaps cost a little.
const (
	scorePrefix      = 100
	scoreConsecutive = 10
	scoreLetter      = 1
	costGap          = 1
)

// Match scores query as a case-insensitive subsequence of name. ok is
// false when it is not one.
func Match(query, name string) (score int, ok bool) {
	q, n := []rune(strings.ToLower(query)), []rune(strings.ToLower(name))
	if len(q) == 0 {
		return 0, true
	}
	last := -1
	for _, r := range q {
		i := slices.Index(n[last+1:], r)
		if i < 0 {
			return 0, false
		}
		pos := last + 1 + i
		switch pos {
		case 0:
			score += scorePrefix
		case last + 1:
			score += scoreConsecutive
		default:
			score -= costGap * (pos - last - 1)
		}
		score += scoreLetter
		last = pos
	}
	return score, true
}

// Filter returns the commands matching query, best first, then by name.
func (s *Set) Filter(query string) []Hit {
	var hits []Hit
	for _, sp := range s.specs {
		if score, ok := Match(query, string(sp.Name)); ok {
			hits = append(hits, Hit{Spec: sp, Score: score})
		}
	}
	slices.SortStableFunc(hits, func(a, b Hit) int { return cmp.Compare(b.Score, a.Score) })
	return hits
}
