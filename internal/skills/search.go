package skills

import (
	"math"
	"sort"
	"strings"
	"unicode"
)

// Hit is a search result.
type Hit struct {
	Resolved
	Score float64
}

// Search ranks the viewer's effective skills with BM25 over name, description,
// tags and body. Name and description terms count more than body terms.
func (c *Catalog) Search(v Viewer, query string, limit int) []Hit {
	terms := tokenize(query)
	skills := c.Effective(v)
	if len(terms) == 0 || len(skills) == 0 {
		return nil
	}
	docs := make([][]string, len(skills))
	var total float64
	df := map[string]int{}
	for i, s := range skills {
		var d []string
		for k := 0; k < 3; k++ {
			d = append(d, tokenize(s.Name)...)
		}
		for k := 0; k < 2; k++ {
			d = append(d, tokenize(s.Front.Description)...)
			d = append(d, tokenize(strings.Join(s.Front.Tags, " "))...)
		}
		d = append(d, tokenize(s.Body)...)
		docs[i] = d
		total += float64(len(d))
		seen := map[string]bool{}
		for _, t := range d {
			if !seen[t] {
				seen[t] = true
				df[t]++
			}
		}
	}
	avg := total / float64(len(docs))
	const k1, b = 1.2, 0.75
	n := float64(len(docs))

	var hits []Hit
	for i, d := range docs {
		tf := map[string]int{}
		for _, t := range d {
			tf[t]++
		}
		var score float64
		for _, q := range terms {
			f := float64(tf[q])
			if f == 0 {
				continue
			}
			idf := math.Log(1 + (n-float64(df[q])+0.5)/(float64(df[q])+0.5))
			score += idf * f * (k1 + 1) / (f + k1*(1-b+b*float64(len(d))/avg))
		}
		if score > 0 {
			hits = append(hits, Hit{Resolved: skills[i], Score: score})
		}
	}
	sort.Slice(hits, func(i, j int) bool {
		if hits[i].Score != hits[j].Score {
			return hits[i].Score > hits[j].Score
		}
		return hits[i].Name < hits[j].Name
	})
	if limit > 0 && len(hits) > limit {
		hits = hits[:limit]
	}
	return hits
}

func tokenize(s string) []string {
	fields := strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	out := fields[:0]
	for _, f := range fields {
		if len([]rune(f)) > 1 {
			out = append(out, f)
		}
	}
	return out
}
