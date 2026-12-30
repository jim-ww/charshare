// Package tokens estimates how many tokens a text takes, using OpenAI's
// cl100k_base encoding. Other models split text differently, but closely
// enough for an estimate in any language.
package tokens

import (
	"bytes"
	"compress/gzip"
	"container/heap"
	_ "embed"
	"hash/maphash"
	"io"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

// The vocabulary is from github.com/openai/tiktoken (MIT license), packed by
// cmd/pack-tokens.
//
//go:embed cl100k_base.gz
var packed []byte

var vocabulary = sync.OnceValue(func() map[string]int {
	r, err := gzip.NewReader(bytes.NewReader(packed))
	if err != nil {
		panic(err)
	}
	data, err := io.ReadAll(r)
	if err != nil {
		panic(err)
	}
	all := string(data)
	ranks := make(map[string]int, 100_256)
	for i := 0; i < len(all); {
		end := i + 1 + int(all[i])
		ranks[all[i+1:end]] = len(ranks)
		i = end
	}
	return ranks
})

// counts remembers the results for longer texts, by hash, as all messages of a
// chat are counted again whenever one is added.
var counts struct {
	sync.Mutex
	byHash map[uint64]int
}

const (
	minRemembered = 32 // bytes
	maxRemembered = 20_000
)

var hashSeed = maphash.MakeSeed()

// Count returns the number of tokens in text.
func Count(text string) int {
	if len(text) < minRemembered {
		return count(text)
	}
	hash := maphash.String(hashSeed, text)
	counts.Lock()
	n, known := counts.byHash[hash]
	counts.Unlock()
	if known {
		return n
	}
	n = count(text)
	counts.Lock()
	defer counts.Unlock()
	if counts.byHash == nil || len(counts.byHash) >= maxRemembered {
		counts.byHash = map[uint64]int{}
	}
	counts.byHash[hash] = n
	return n
}

func count(text string) int {
	ranks := vocabulary()
	n := 0
	for text != "" {
		size := nextPiece(text)
		if _, ok := ranks[text[:size]]; ok {
			n++ // most words are one token
		} else {
			n += len(split(text[:size]))
		}
		text = text[size:]
	}
	return n
}

// TrimStart removes the first n tokens of text.
func TrimStart(text string, n int) string {
	for n > 0 && text != "" {
		size := nextPiece(text)
		parts := split(text[:size])
		if len(parts) <= n {
			n -= len(parts)
			text = text[size:]
			continue
		}
		text = text[parts[n]:]
		// A token can end inside a character.
		for text != "" && !utf8.RuneStart(text[0]) {
			text = text[1:]
		}
		break
	}
	return text
}

func isLetter(r rune) bool  { return unicode.IsLetter(r) }
func isNumber(r rune) bool  { return unicode.IsNumber(r) }
func isNewline(r rune) bool { return r == '\r' || r == '\n' }
func isSymbol(r rune) bool  { return !unicode.IsSpace(r) && !isLetter(r) && !isNumber(r) }

// span returns the length of the longest prefix of matching characters.
func span(text string, match func(rune) bool) int {
	if i := strings.IndexFunc(text, func(r rune) bool { return !match(r) }); i >= 0 {
		return i
	}
	return len(text)
}

// nextPiece returns the size of the first piece of text, as matched by
// cl100k's pattern. Tokens never cross pieces.
//
//	(?i:'s|'t|'re|'ve|'m|'ll|'d)|[^\r\n\p{L}\p{N}]?\p{L}+|\p{N}{1,3}|
//	 ?[^\s\p{L}\p{N}]+[\r\n]*|\s*[\r\n]+|\s+(?!\S)|\s+
func nextPiece(text string) int {
	if text[0] == '\'' {
		for _, suffix := range []string{"s", "t", "re", "ve", "m", "ll", "d"} {
			if end := 1 + len(suffix); len(text) >= end && strings.EqualFold(text[1:end], suffix) {
				return end
			}
		}
	}
	first, size := utf8.DecodeRuneInString(text)
	switch {
	case isLetter(first):
		return span(text, isLetter)
	case isNumber(first):
		count := 0
		return span(text, func(r rune) bool { count++; return count <= 3 && isNumber(r) })
	}
	if !isNewline(first) {
		if letters := span(text[size:], isLetter); letters > 0 {
			return size + letters
		}
	}
	start := 0
	if first == ' ' {
		start = 1
	}
	if symbols := span(text[start:], isSymbol); symbols > 0 {
		end := start + symbols
		return end + span(text[end:], isNewline)
	}
	spaces := span(text, unicode.IsSpace)
	if newline := strings.LastIndexAny(text[:spaces], "\r\n"); newline >= 0 {
		return newline + 1
	}
	if spaces == len(text) {
		return spaces
	}
	// The last space belongs to what follows.
	_, last := utf8.DecodeLastRuneInString(text[:spaces])
	if spaces > last {
		return spaces - last
	}
	return spaces
}

// split returns where each token of a piece starts. It joins the pair with the
// lowest rank until none is left.
func split(piece string) []int {
	ranks := vocabulary()
	if _, ok := ranks[piece]; ok || len(piece) == 1 {
		return []int{0}
	}
	// next[i] and previous[i] link the tokens starting at byte i.
	next, previous := make([]int, len(piece)+1), make([]int, len(piece)+1)
	for i := range next {
		next[i], previous[i] = i+1, i-1
	}
	var queue pairs
	add := func(start int) {
		if start < 0 || next[start] >= len(piece) {
			return
		}
		end := next[next[start]]
		if rank, ok := ranks[piece[start:end]]; ok {
			heap.Push(&queue, pair{rank, start, end})
		}
	}
	for i := range len(piece) - 1 {
		add(i)
	}
	joined := make([]bool, len(piece)+1)
	for len(queue) > 0 {
		p := heap.Pop(&queue).(pair)
		if joined[p.start] || next[p.start] >= len(piece) || next[next[p.start]] != p.end {
			continue // outdated
		}
		middle := next[p.start]
		joined[middle] = true
		next[p.start], previous[p.end] = p.end, p.start
		add(previous[p.start])
		add(p.start)
	}
	var starts []int
	for i := 0; i < len(piece); i = next[i] {
		starts = append(starts, i)
	}
	return starts
}

type pair struct{ rank, start, end int }

type pairs []pair

func (p pairs) Len() int { return len(p) }
func (p pairs) Less(i, j int) bool {
	return p[i].rank < p[j].rank || p[i].rank == p[j].rank && p[i].start < p[j].start
}
func (p pairs) Swap(i, j int) { p[i], p[j] = p[j], p[i] }
func (p *pairs) Push(x any)   { *p = append(*p, x.(pair)) }
func (p *pairs) Pop() any {
	old := *p
	last := old[len(old)-1]
	*p = old[:len(old)-1]
	return last
}
