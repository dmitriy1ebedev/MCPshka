package memory

import (
	"context"
	"math"
	"path/filepath"
	"sort"
	"strings"
)

const defaultSimilarity = 0.85

type similarityDoc struct {
	terms   []string
	weights map[string]float64
	vector  []float32
	body    string
	// marks are the title tokens with digits (versions, dates, card ids):
	// two records that name different ones are different facts however
	// alike their text (0.19.10 and 0.20.0 release notes, 02.12).
	marks string
}

func (s *Store) similarGroups(ctx context.Context, recs []auditRec, threshold float64, clashes map[[2]string]bool) ([][]auditRec, error) {
	docs := make([]similarityDoc, len(recs))
	df := map[string]int{}
	lengths := make([]float64, len(recs))
	var total float64
	vectors := vectorsAt(filepath.Dir(s.file))
	for i, r := range recs {
		d := &docs[i]
		d.body = normalizeBody(r.body)
		d.marks = titleMarks(r.title)
		d.vector = vectors.Embed(r.title + " " + r.title + " " + r.body)
		d.weights = map[string]float64{}
		for _, field := range []struct {
			text   string
			weight float64
		}{{r.title, 3}, {r.body, 1}} {
			for _, word := range wordTokens(segment(field.text)) {
				if !stopWords[word] {
					d.weights[word] += field.weight
					lengths[i] += field.weight
				}
			}
		}
		total += lengths[i]
		for word := range d.weights {
			df[word]++
			d.terms = append(d.terms, word)
		}
		sort.Strings(d.terms)
	}
	avg := total / float64(max(1, len(docs)))
	for i, d := range docs {
		var norm float64
		for _, word := range d.terms {
			tf, n := d.weights[word], float64(df[word])
			idf := math.Log1p((float64(len(docs)) - n + 0.5) / (n + 0.5))
			w := math.Sqrt(idf) * (2.2 * tf) / (tf + 1.2*(0.25+0.75*lengths[i]/avg))
			d.weights[word] = w
			norm += w * w
		}
		for _, word := range d.terms {
			d.weights[word] /= math.Sqrt(norm)
		}
	}
	type edge struct {
		a, b  int
		score float64
	}
	var edges []edge
	for i, a := range docs {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		for j := i + 1; j < len(docs); j++ {
			if recs[i].kind != recs[j].kind || clashes[conflictKey(recs[i].id, recs[j].id)] {
				continue
			}
			b := docs[j]
			if a.marks != b.marks {
				continue
			}
			score := 1.0
			if len(a.body) < 40 || a.body != b.body {
				score = similarityScore(a, b)
			}
			if score >= threshold {
				edges = append(edges, edge{i, j, score})
			}
		}
	}
	// Prefer stronger edges when a transitive link would join conflicting facts.
	sort.SliceStable(edges, func(i, j int) bool { return edges[i].score > edges[j].score })
	owner := make([]int, len(recs))
	members := make([][]int, len(recs))
	for i := range recs {
		owner[i] = i
		members[i] = []int{i}
	}
	for _, e := range edges {
		a, b := owner[e.a], owner[e.b]
		if a == b {
			continue
		}
		compatible := true
		for _, i := range members[a] {
			for _, j := range members[b] {
				if clashes[conflictKey(recs[i].id, recs[j].id)] {
					compatible = false
					break
				}
			}
			if !compatible {
				break
			}
		}
		if !compatible {
			continue
		}
		for _, j := range members[b] {
			owner[j] = a
		}
		members[a] = append(members[a], members[b]...)
		members[b] = nil
	}
	var groups [][]auditRec
	for _, indices := range members {
		if len(indices) < 2 {
			continue
		}
		group := make([]auditRec, 0, len(indices))
		for _, i := range indices {
			group = append(group, recs[i])
		}
		sort.Slice(group, func(i, j int) bool {
			a, b := group[i], group[j]
			if !a.from.Equal(b.from) {
				return a.from.After(b.from)
			}
			if len(a.body) != len(b.body) {
				return len(a.body) > len(b.body)
			}
			return a.id < b.id
		})
		groups = append(groups, group)
	}
	return groups, nil
}

func titleMarks(title string) string {
	var marks []string
	for _, word := range wordTokens(title) {
		if strings.ContainsAny(word, "0123456789") {
			marks = append(marks, word)
		}
	}
	sort.Strings(marks)
	return strings.Join(marks, " ")
}

// Cosine over BM25 weights keeps the lexical score comparable across queries.
func similarityScore(a, b similarityDoc) float64 {
	if len(a.terms) > len(b.terms) {
		a, b = b, a
	}
	var lexical float64
	for _, word := range a.terms {
		lexical += a.weights[word] * b.weights[word]
	}
	if len(a.vector) == 0 || len(b.vector) == 0 {
		return min(1, lexical)
	}
	var dot float64
	for i, x := range a.vector {
		dot += float64(x) * float64(b.vector[i])
	}
	return min(1, 0.8*lexical+0.2*max(0, dot))
}
