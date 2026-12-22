package jsparser

import (
	"math"
	"sort"
	"strings"
	"sync"
)

// noChar is what reading outside the source gives. Acornima uses the same value; its low 16 bits are
// zero, so a comparison with any character fails.
const noChar = math.MinInt32

const (
	flagIdentifierStart = 1 << iota
	flagIdentifierPart
)

// identifierFlags builds the lookup table for the characters below U+10000 on first use.
var identifierFlags = sync.OnceValue(func() *[1 << 16]uint8 {
	flags := new([1 << 16]uint8)
	for _, r := range identifierStartRanges {
		for c := r.lo; c <= r.hi; c++ {
			flags[c] = flagIdentifierStart | flagIdentifierPart
		}
	}
	for _, r := range identifierPartRanges {
		for c := r.lo; c <= r.hi; c++ {
			flags[c] = flagIdentifierPart
		}
	}
	return flags
})

func isIdentifierStart(cp int) bool {
	return isIdentifier(cp, flagIdentifierStart, identifierStartAstralRanges)
}

func isIdentifierPart(cp int) bool {
	return isIdentifier(cp, flagIdentifierPart, identifierPartAstralRanges)
}

func isIdentifier(cp int, flag uint8, astral []codeRange) bool {
	if cp < 0 {
		return false
	}
	if cp > 0xffff {
		return inRanges(cp, astral)
	}
	return identifierFlags()[cp]&flag != 0
}

func inRanges(cp int, ranges []codeRange) bool {
	i := sort.Search(len(ranges), func(i int) bool { return int(ranges[i].hi) >= cp })
	return i < len(ranges) && int(ranges[i].lo) <= cp
}

func isWhiteSpace(c uint16) bool {
	switch c {
	case ' ', '\t', '\v', '\f', 0xa0, 0x1680, 0x202f, 0x205f, 0x3000, 0xfeff:
		return true
	}
	return c >= 0x2000 && c <= 0x200a
}

func isNewLine(c int) bool {
	return c == '\n' || c == '\r' || c == 0x2028 || c == 0x2029
}

func isDecimalDigit(c int) bool     { return c >= '0' && c <= '9' }
func isOctalDigit(c int) bool       { return c >= '0' && c <= '7' }
func isLatinLetter(c int) bool      { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }
func isHighSurrogate(c int) bool    { return c >= 0xd800 && c <= 0xdbff }
func isLowSurrogate(c int) bool     { return c >= 0xdc00 && c <= 0xdfff }
func joinSurrogates(hi, lo int) int { return (hi-0xd800)<<10 + (lo - 0xdc00) + 0x10000 }

// unitCount returns how many UTF-16 units a code point takes.
func unitCount(cp int) int {
	if cp > 0xffff {
		return 2
	}
	return 1
}

// charAt returns the unit at a place before end, or noChar.
func charAt(s []uint16, i, end int) int {
	if i >= end || i < 0 || i >= len(s) {
		return noChar
	}
	return int(s[i])
}

// codePointAt is charAt for a whole code point; a lone surrogate counts as one.
func codePointAt(s []uint16, i, end int) int {
	c := charAt(s, i, end)
	if isHighSurrogate(c) {
		if low := charAt(s, i+1, end); isLowSurrogate(low) {
			return joinSurrogates(c, low)
		}
	}
	return c
}

// indexUnit returns the first place of c at or after from and before end, or -1.
func indexUnit(s []uint16, c uint16, from, end int) int {
	for i := from; i < end; i++ {
		if s[i] == c {
			return i
		}
	}
	return -1
}

func equalsASCII(s []uint16, text string) bool {
	if len(s) != len(text) {
		return false
	}
	for i := range s {
		if s[i] != uint16(text[i]) {
			return false
		}
	}
	return true
}

// digitValue returns the value of a digit in bases up to 36 and a large number for other characters.
// Like Acornima it does not look for an upper bound, which only the base check of the caller sets.
func digitValue(c int) uint64 {
	switch {
	case isDecimalDigit(c):
		return uint64(c - '0')
	case c >= 'a':
		return uint64(uint16(c - 'a' + 10))
	case c >= 'A':
		return uint64(c - 'A' + 10)
	}
	return math.MaxUint16
}

// nextLineBreak returns the place after the first line break from start on, or -1. A break that starts
// before end counts even when it ends after it, which happens between the characters of "\r\n".
func nextLineBreak(s []uint16, start, end int) int {
	for i := start; i < end; i++ {
		switch charAt(s, i, len(s)) {
		case '\r':
			if charAt(s, i+1, len(s)) == '\n' {
				return i + 2
			}
			return i + 1
		case '\n', 0x2028, 0x2029:
			return i + 1
		}
	}
	return -1
}

// lineInfo finds the line and column of an offset. Errors use it instead of the running line count of
// the tokenizer, which nodes use.
func lineInfo(s []uint16, offset int) (line, column int) {
	line = 1
	lineStart := 0
	for {
		next := nextLineBreak(s, lineStart, offset)
		if next < 0 || next > offset {
			return line, offset - lineStart
		}
		line++
		lineStart = next
	}
}

func nameSet(names string) map[string]bool {
	set := map[string]bool{}
	for _, name := range strings.Fields(names) {
		set[name] = true
	}
	return set
}
