package jsparser

import (
	"fmt"
	"math"
	"unicode/utf16"
)

// regExpMode is the dialect the flags of a regular expression choose. Without u and v, old rules let
// nearly every escape and lone bracket pass.
type regExpMode uint8

const (
	regExpLegacy regExpMode = iota
	regExpUnicode
	regExpUnicodeSets
)

type groupKind uint8

const (
	groupUnknown groupKind = iota
	groupCapturing
	groupNamed
	groupNonCapturing
	groupLookahead
	groupNegativeLookahead
	groupLookbehind
	groupNegativeLookbehind
	groupModifier
)

// groupPrefixLengths is how many characters stand between "(" and the content of a group.
var groupPrefixLengths = map[groupKind]int{groupNonCapturing: 2, groupLookahead: 2, groupNegativeLookahead: 2,
	groupLookbehind: 3, groupNegativeLookbehind: 3}

// groupNames are the names used in one alternative of a group. The same name may appear twice only in
// different alternatives.
type groupNames struct {
	names  []string
	parent *groupNames
}

func (g *groupNames) has(name string) bool {
	for _, known := range g.names {
		if known == name {
			return true
		}
	}
	return false
}

func (g *groupNames) add(name string) bool {
	for scope := g; scope != nil; scope = scope.parent {
		if scope.has(name) {
			return false
		}
	}
	g.names = append(g.names, name)
	return true
}

type regExpGroup struct {
	kind         groupKind
	alternatives []*groupNames
}

// What a class holds in place of the start of a range.
const (
	rangeNotStarted   = math.MaxInt32
	rangeStartIsClass = math.MaxInt32 - 1
)

const maxCodePoint = 0x10ffff

// regExpChecker reads a regular expression once for its brackets and names and once in full.
type regExpChecker struct {
	t       *tokenizer
	pattern []uint16
	flags   []uint16
	start   int
	mode    regExpMode

	pos int
	// groupCount and names come from the first reading, because \2 and \k<a> may stand before their group.
	groupCount int
	names      map[string]bool
	groups     []regExpGroup
	// quantifierError is the text for a quantifier that would follow here, or empty when one may.
	quantifierError string

	inClass bool
	// rangeStart is the last character of a class, which a "-" makes the start of a range. While the
	// end of the range is awaited it holds the bitwise complement, a negative number.
	rangeStart int
}

// checkRegExp refuses a regular expression JavaScript would refuse. start is the place of its first
// character after the slash.
func checkRegExp(t *tokenizer, pattern []uint16, start int, flags []uint16, flagsStart int) {
	c := &regExpChecker{t: t, pattern: pattern, flags: flags, start: start}
	c.checkFlags(flagsStart)
	c.checkBrackets()
	if len(c.names) > 0 {
		c.groups = append(c.groups, regExpGroup{alternatives: []*groupNames{{}}})
	}
	c.quantifierError = msgRegExpNothingToRepeat
	c.checkPattern()
}

func (c *regExpChecker) raise(pos int, message string) {
	pattern, flags := string(utf16.Decode(c.pattern)), string(utf16.Decode(c.flags))
	c.t.raise(c.start+pos, fmt.Sprintf(message, pattern, flags))
}

func (c *regExpChecker) checkFlags(flagsStart int) {
	seen := map[uint16]bool{}
	for _, flag := range c.flags {
		switch flag {
		case 'g', 'i', 'm', 'y', 's', 'd':
		case 'u':
			c.mode = regExpUnicode
		case 'v':
			c.mode = regExpUnicodeSets
		default:
			c.t.raise(flagsStart, msgInvalidRegExpFlags)
		}
		if seen[flag] {
			c.t.raise(flagsStart, msgInvalidRegExpFlags)
		}
		seen[flag] = true
	}
	if seen['u'] && seen['v'] {
		c.t.raise(flagsStart, msgInvalidRegExpFlags)
	}
}

// charAt returns a character of the pattern, or noChar outside of it.
func (c *regExpChecker) charAt(i int) int { return charAt(c.pattern, i, len(c.pattern)) }

func (c *regExpChecker) index(char uint16, from int) int {
	return indexUnit(c.pattern, char, from, len(c.pattern))
}

// checkBrackets is the first reading. It counts the groups and refuses brackets that do not match.
func (c *regExpChecker) checkBrackets() {
	strict := c.mode != regExpLegacy
	groups, classes := 0, 0
	inBraces := false
	for i := 0; i < len(c.pattern); i++ {
		char := c.pattern[i]
		if classes > 0 && char != '\\' && char != '[' && char != ']' {
			continue
		}
		switch char {
		case '\\':
			if i+1 >= len(c.pattern) {
				c.raise(i, msgRegExpEscapeAtEndOfPattern)
			}
			i++
		case '(':
			groups++
			i = c.countGroup(i)
		case ')':
			if groups == 0 {
				c.raise(i, msgRegExpUnmatchedParen)
			}
			groups--
		case '{':
			if inBraces && strict {
				c.raise(i, msgRegExpIncompleteQuantifier)
			}
			inBraces = true
		case '}':
			if !inBraces && strict {
				c.raise(i, msgRegExpLoneQuantifierBrackets)
			}
			inBraces = false
		case '[':
			if classes == 0 || c.mode == regExpUnicodeSets {
				classes++
			}
		case ']':
			if classes > 0 {
				classes--
			} else if strict {
				c.raise(i, msgRegExpLoneQuantifierBrackets)
			}
		}
	}
	if groups > 0 {
		c.raise(len(c.pattern), msgRegExpUnterminatedGroup)
	}
	if classes > 0 {
		c.raise(len(c.pattern), msgRegExpUnterminatedCharacterClass)
	}
	if inBraces && strict {
		c.raise(len(c.pattern), msgRegExpLoneQuantifierBrackets)
	}
}

// countGroup notes the group at i and returns the last place of what it read.
func (c *regExpChecker) countGroup(i int) int {
	switch c.groupKind(i) {
	case groupCapturing:
		c.groupCount++
	case groupNamed:
		c.groupCount++
		name, end := c.readGroupName(i + 1)
		if c.names == nil {
			c.names = map[string]bool{}
		}
		c.names[name] = true
		return end
	case groupModifier:
		return c.checkModifiers(i)
	case groupUnknown:
		c.raise(i, msgRegExpInvalidGroup)
	}
	return i
}

func (c *regExpChecker) groupKind(i int) groupKind {
	if c.charAt(i+1) != '?' {
		return groupCapturing
	}
	switch c.charAt(i + 2) {
	case ':':
		return groupNonCapturing
	case '=':
		return groupLookahead
	case '!':
		return groupNegativeLookahead
	case '<':
		switch c.charAt(i + 3) {
		case '=':
			return groupLookbehind
		case '!':
			return groupNegativeLookbehind
		}
		return groupNamed
	case '-', 'i', 'm', 's':
		return groupModifier
	}
	return groupUnknown
}

// checkModifiers checks a group such as (?i-s: and returns the place of its colon.
func (c *regExpChecker) checkModifiers(start int) int {
	var seen [2]map[int]bool
	seen[0], seen[1] = map[int]bool{}, map[int]bool{}
	part := 0
	for i := start + 2; ; i++ {
		switch char := c.charAt(i); char {
		case 'i', 'm', 's':
			if seen[0][char] || seen[1][char] {
				c.raise(i, msgRegExpRepeatedFlag)
			}
			seen[part][char] = true
		case '-':
			if part == 1 {
				c.raise(i, msgRegExpMultipleFlagDashes)
			}
			part = 1
		case ':':
			if part == 1 && len(seen[0])+len(seen[1]) == 0 {
				c.raise(i-1, msgRegExpInvalidFlagGroup)
			}
			return i
		default:
			c.raise(start, msgRegExpInvalidGroup)
		}
	}
}

// readGroupName reads "<name>" after the character at i. It returns the name and the place of ">", or an
// empty name when no "<" follows.
func (c *regExpChecker) readGroupName(i int) (name string, end int) {
	if c.charAt(i+1) != '<' {
		return "", i
	}
	start := i + 2
	if end = c.index('>', start); end >= 0 {
		if units, ok := c.readIdentifier(start, end); ok {
			return string(utf16.Decode(units)), end
		}
	}
	c.raise(start, msgRegExpInvalidCaptureGroupName)
	return "", i
}

// readIdentifier reads a name that fills the pattern from i to end.
func (c *regExpChecker) readIdentifier(i, end int) (name []uint16, ok bool) {
	for first := true; i < end; first = false {
		cp := codePointAt(c.pattern, i, end)
		if cp != '\\' {
			i += unitCount(cp)
		} else if cp, i = c.readNameEscape(i, end); i < 0 {
			return nil, false
		}
		if first && !isIdentifierStart(cp) || !isIdentifierPart(cp) {
			return nil, false
		}
		name = appendCodePoint(name, cp)
	}
	return name, len(name) > 0
}

// readNameEscape reads an escape in a name. It returns the place after it, or -1 when it is no \u escape.
func (c *regExpChecker) readNameEscape(start, end int) (cp, next int) {
	i := start + 1
	if charAt(c.pattern, i, end) != 'u' {
		return 0, -1
	}
	ok := false
	if charAt(c.pattern, i+1, end) == '{' {
		cp, i, ok = c.readBracedCodePoint(i, end)
	} else {
		cp, i, ok = c.readUnicodeUnits(i, end)
	}
	if !ok {
		c.raise(start, msgRegExpInvalidUnicodeEscape)
	}
	return cp, i + 1
}

// readHexEscape reads the digits after the character at i and returns the place of the last one.
func (c *regExpChecker) readHexEscape(i, end, length int) (value, last int, ok bool) {
	if i+length >= end {
		return 0, i, false
	}
	value, ok = parseUnits(c.pattern[i+1:i+1+length], 16)
	if !ok {
		return 0, i, false
	}
	return value, i + length, true
}

// readUnicodeUnits reads the four digits after the "u" at i, and a second escape when the two make a
// surrogate pair.
func (c *regExpChecker) readUnicodeUnits(i, end int) (cp, last int, ok bool) {
	cp, last, ok = c.readHexEscape(i, end, 4)
	if ok && isHighSurrogate(cp) && charAt(c.pattern, last+1, end) == '\\' && charAt(c.pattern, last+2, end) == 'u' {
		if low, lowEnd, lowOK := c.readHexEscape(last+2, end, 4); lowOK && isLowSurrogate(low) {
			return joinSurrogates(cp, low), lowEnd, true
		}
	}
	return cp, last, ok
}

// readBracedCodePoint reads "{digits}" after the "u" at i and returns the place of "}".
func (c *regExpChecker) readBracedCodePoint(i, end int) (cp, last int, ok bool) {
	last = indexUnit(c.pattern, '}', i+2, end)
	if last < 0 {
		return 0, i, false
	}
	cp, ok = parseUnits(c.pattern[i+2:last], 16)
	return cp, last, ok && cp <= maxCodePoint
}

// parseUnits reads a whole number as .NET's int.TryParse does, which lets zero characters follow the
// digits. It returns false for a number above 2147483647.
func parseUnits(s []uint16, base uint64) (value int, ok bool) {
	i := 0
	for ; i < len(s) && digitValue(int(s[i])) < base; i++ {
		if value = value*int(base) + int(digitValue(int(s[i]))); value > math.MaxInt32 {
			return 0, false
		}
	}
	if i == 0 {
		return 0, false
	}
	for ; i < len(s); i++ {
		if s[i] != 0 {
			return 0, false
		}
	}
	return value, true
}

// checkPattern is the second reading.
func (c *regExpChecker) checkPattern() {
	for c.pos = 0; c.pos < len(c.pattern); c.pos++ {
		switch c.pattern[c.pos] {
		case '[':
			if c.mode == regExpUnicodeSets {
				c.checkSetClass()
			} else {
				c.checkClass()
			}
			c.quantifierError = ""
		case '(':
			c.enterGroup()
			c.quantifierError = msgRegExpNothingToRepeat
		case ')':
			c.leaveGroup()
		case '|':
			if len(c.names) > 0 {
				group := &c.groups[len(c.groups)-1]
				group.alternatives = append(group.alternatives, &groupNames{parent: group.alternatives[0].parent})
			}
			c.quantifierError = msgRegExpNothingToRepeat
		case '^', '$':
			c.quantifierError = msgRegExpNothingToRepeat
		case '*', '+', '?':
			if c.quantifierError != "" {
				c.raise(c.pos, c.quantifierError)
			}
			c.endQuantifier()
		case '{':
			if c.checkRangeQuantifier() {
				c.endQuantifier()
			} else if c.mode != regExpLegacy {
				c.raise(c.pos, msgRegExpIncompleteQuantifier)
			} else {
				c.quantifierError = ""
			}
		case '\\':
			if c.mode == regExpLegacy {
				c.checkLegacyEscape()
			} else {
				c.checkEscape()
			}
		default:
			c.quantifierError = ""
		}
	}
}

// endQuantifier skips the "?" that makes a quantifier lazy.
func (c *regExpChecker) endQuantifier() {
	if c.charAt(c.pos+1) == '?' {
		c.pos++
	}
	c.quantifierError = msgRegExpNothingToRepeat
}

func (c *regExpChecker) enterGroup() {
	kind := c.groupKind(c.pos)
	group := regExpGroup{kind: kind}
	if len(c.names) > 0 {
		outer := c.groups[len(c.groups)-1].alternatives
		names := outer[len(outer)-1]
		if kind == groupNamed {
			if name, _ := c.readGroupName(c.pos + 1); !names.add(name) {
				c.raise(c.pos+3, msgRegExpDuplicateCaptureGroupName)
			}
		}
		group.alternatives = []*groupNames{{parent: names}}
	}
	c.groups = append(c.groups, group)
	switch kind {
	case groupNamed:
		c.pos = c.index('>', c.pos+3)
	case groupModifier:
		c.pos = c.checkModifiers(c.pos)
	default:
		c.pos += groupPrefixLengths[kind]
	}
}

func (c *regExpChecker) leaveGroup() {
	group := c.groups[len(c.groups)-1]
	c.groups = c.groups[:len(c.groups)-1]
	for _, alternative := range group.alternatives {
		for _, name := range alternative.names {
			if !alternative.parent.has(name) {
				alternative.parent.names = append(alternative.parent.names, name)
			}
		}
	}
	c.quantifierError = ""
	switch group.kind {
	case groupLookbehind, groupNegativeLookbehind:
		c.quantifierError = msgRegExpInvalidQuantifier
	case groupLookahead, groupNegativeLookahead:
		if c.mode != regExpLegacy {
			c.quantifierError = msgRegExpInvalidQuantifier
		}
	}
}

// checkRangeQuantifier reads {2}, {2,} or {2,4} and returns false when the brace starts none of them. A
// count above 2147483647 turns the checks off, as in Acornima.
func (c *regExpChecker) checkRangeQuantifier() bool {
	from := c.pos + 1
	end := c.index('}', from)
	if end <= from {
		return false
	}
	comma := indexUnit(c.pattern, ',', from, end)
	minEnd := comma
	if comma < 0 {
		minEnd = end
	}
	lowest, ok := parseCount(c.pattern[from:minEnd])
	if !ok || minEnd == from {
		return false
	}
	highest := lowest
	if comma == end-1 {
		highest = math.MaxInt32
	} else if comma >= 0 {
		if highest, ok = parseCount(c.pattern[comma+1 : end]); !ok {
			return false
		}
	}
	if lowest >= 0 && highest >= 0 {
		if lowest > highest {
			c.raise(c.pos, msgRegExpRangeOutOfOrder)
		}
		if c.quantifierError != "" {
			c.raise(c.pos, c.quantifierError)
		}
	}
	c.pos = end
	return true
}

// parseCount returns -1 for digits that make too large a number and false for anything but digits.
func parseCount(s []uint16) (count int, ok bool) {
	if count, ok = parseUnits(s, 10); ok {
		return count, true
	}
	for _, char := range s {
		if !isDecimalDigit(int(char)) {
			return 0, false
		}
	}
	return -1, true
}

// checkClass reads a class such as [^a-z] and stops at its "]".
func (c *regExpChecker) checkClass() {
	c.inClass = true
	c.rangeStart = rangeNotStarted
	c.pos++
	if c.charAt(c.pos) == '^' {
		c.pos++
	}
	for ; c.charAt(c.pos) != ']'; c.pos++ {
		switch char := c.charAt(c.pos); {
		case char < 0:
			c.raise(c.pos, msgRegExpUnterminatedCharacterClass)
		case char == '-' && c.rangeStart >= 0 && c.rangeStart != rangeNotStarted:
			c.rangeStart = ^c.rangeStart
		case char == '\\' && c.mode == regExpLegacy:
			c.checkLegacyEscape()
		case char == '\\':
			c.checkEscape()
		default:
			pos := c.pos
			if c.mode == regExpUnicode {
				char = codePointAt(c.pattern, pos, len(c.pattern))
				c.pos += unitCount(char) - 1
			}
			c.addToClass(char, pos)
		}
	}
	c.inClass = false
}

// addToClass takes a character of a class and checks the range it ends.
func (c *regExpChecker) addToClass(char, pos int) {
	if c.rangeStart >= 0 {
		c.rangeStart = char
		return
	}
	start := ^c.rangeStart
	if start > char {
		if start <= maxCodePoint {
			c.raise(pos, msgRegExpRangeOutOfOrderCharacterClass)
		}
		if c.mode != regExpLegacy {
			c.raise(pos, msgRegExpInvalidCharacterClass)
		}
	}
	c.rangeStart = rangeNotStarted
}

// addCharacter takes a character that was written as an escape.
func (c *regExpChecker) addCharacter(char, pos int) {
	if c.inClass {
		c.addToClass(char, pos)
	} else {
		c.quantifierError = ""
	}
}

// checkLegacyEscape reads an escape of a regular expression without u and v and stops at its last
// character. An escape without a meaning stands for its character.
func (c *regExpChecker) checkLegacyEscape() {
	start := c.pos
	c.pos++
	char := c.charAt(c.pos)
	switch char {
	case 'u', 'x':
		length := 2
		if char == 'u' {
			length = 4
		}
		if value, last, ok := c.readHexEscape(c.pos, len(c.pattern), length); ok {
			char, c.pos = value, last
		}
	case 'c':
		next := c.charAt(c.pos + 1)
		if isLatinLetter(next) || c.inClass && (next == '_' || isDecimalDigit(next)) {
			char = next & 0x1f
			c.pos++
		} else if c.inClass {
			c.addToClass('\\', start)
		}
	case '0':
		char = c.readOctal()
	case '1', '2', '3', '4', '5', '6', '7', '8', '9':
		if !c.inClass && c.checkBackreference() {
			break
		}
		if char <= '7' {
			char = c.readOctal()
		}
	case 'k':
		if len(c.names) == 0 {
			if !c.inClass {
				c.quantifierError = ""
			}
			return
		}
		if c.inClass {
			c.raise(start, msgRegExpInvalidEscape)
		}
		c.checkNamedBackreference(start)
	case 'D', 'S', 'W', 'd', 's', 'w':
		if c.inClass {
			if c.rangeStart >= 0 {
				c.rangeStart = rangeStartIsClass
			} else {
				c.rangeStart = rangeNotStarted
			}
			return
		}
	case 'b', 'B':
		if !c.inClass {
			c.quantifierError = msgRegExpNothingToRepeat
			return
		}
		if char == 'b' {
			char = '\b'
		}
	default:
		if value, ok := simpleEscape(char, c.inClass); ok {
			char = value
		}
	}
	c.addCharacter(char, start)
}

// simpleEscape returns the character an escape of one letter or sign stands for. It returns false for
// one that has no such meaning.
func simpleEscape(char int, inClass bool) (value int, ok bool) {
	switch char {
	case 'b':
		return '\b', inClass
	case 'f':
		return '\f', true
	case 'n':
		return '\n', true
	case 'r':
		return '\r', true
	case 't':
		return '\t', true
	case 'v':
		return '\v', true
	case '$', '(', ')', '*', '+', '.', '/', '?', '[', '\\', ']', '^', '{', '|', '}':
		return char, true
	case '-':
		return char, inClass
	}
	return 0, false
}

func (c *regExpChecker) readOctal() int {
	value := 0
	limit := min(c.pos+3, len(c.pattern))
	for i := c.pos; i < limit && isOctalDigit(int(c.pattern[i])); i++ {
		next := value<<3 + int(c.pattern[i]-'0')
		if next > 255 {
			break
		}
		value = next
		c.pos = i
	}
	return value
}

// checkBackreference reads a reference such as \12. It returns false when there are fewer groups.
func (c *regExpChecker) checkBackreference() bool {
	end := c.pos + 1
	for isDecimalDigit(c.charAt(end)) {
		end++
	}
	number, ok := parseUnits(c.pattern[c.pos:end], 10)
	if !ok {
		panic(&SyntaxError{Cause: CauseOverflow, Line: 1,
			Description: "Value was either too large or too small for an Int32."})
	}
	if number > c.groupCount {
		return false
	}
	c.pos = end - 1
	return true
}

func (c *regExpChecker) checkNamedBackreference(start int) {
	name, end := c.readGroupName(c.pos)
	if name == "" {
		c.raise(start, msgRegExpInvalidNamedReference)
	}
	if !c.names[name] {
		c.raise(start+3, msgRegExpInvalidNamedCaptureReference)
	}
	c.pos = end
}

// checkEscape reads an escape of a regular expression with u or v and stops at its last character. An
// escape without a meaning is an error here.
func (c *regExpChecker) checkEscape() {
	start := c.pos
	c.pos++
	char := c.charAt(c.pos)
	switch char {
	case 'u', 'x', 'c', '0':
		c.addCharacter(c.readCharacterEscape(start), start)
	case '1', '2', '3', '4', '5', '6', '7', '8', '9':
		if !c.inClass && c.checkBackreference() {
			c.quantifierError = ""
			return
		}
		if c.inClass && char < '8' {
			c.raise(start, msgRegExpInvalidDecimalEscape)
		}
		c.raise(start, msgRegExpInvalidEscape)
	case 'k':
		if c.inClass {
			c.raise(start, msgRegExpInvalidEscape)
		}
		c.checkNamedBackreference(start)
		c.quantifierError = ""
	case 'D', 'S', 'W', 'd', 's', 'w':
		c.addClassEscape(start)
	case 'P', 'p':
		c.checkProperty(char == 'P')
		end := c.index('}', c.pos)
		c.addClassEscape(start)
		c.pos = end
	case 'b', 'B':
		if !c.inClass {
			c.quantifierError = msgRegExpNothingToRepeat
			return
		}
		fallthrough
	default:
		value, ok := simpleEscape(char, c.inClass)
		if !ok {
			c.raise(start, msgRegExpInvalidEscape)
		}
		c.addCharacter(value, start)
	}
}

// addClassEscape takes an escape that stands for many characters, which cannot end a range.
func (c *regExpChecker) addClassEscape(start int) {
	if !c.inClass {
		c.quantifierError = ""
		return
	}
	if c.rangeStart < 0 {
		c.raise(start, msgRegExpInvalidCharacterClass)
	}
	c.rangeStart = rangeStartIsClass
}

// readCharacterEscape reads \u, \x, \c or \0 of a regular expression with u or v; pos stands at the letter
// and ends at the last character.
func (c *regExpChecker) readCharacterEscape(start int) int {
	value, last, ok := 0, c.pos, false
	message := msgRegExpInvalidUnicodeEscape
	next := c.charAt(c.pos + 1)
	switch c.charAt(c.pos) {
	case 'u':
		if next == '{' {
			value, last, ok = c.readBracedCodePoint(c.pos, len(c.pattern))
		} else {
			value, last, ok = c.readUnicodeUnits(c.pos, len(c.pattern))
		}
	case 'x':
		value, last, ok = c.readHexEscape(c.pos, len(c.pattern), 2)
		message = msgRegExpInvalidEscape
	case 'c':
		value, last, ok = next&0x1f, c.pos+1, isLatinLetter(next)
	default:
		ok = !isDecimalDigit(next)
		message = msgRegExpInvalidDecimalEscape
	}
	if !ok {
		c.raise(start, message)
	}
	c.pos = last
	return value
}

// checkProperty checks the name in \p{name} or \P{name}; pos stands at the letter. It returns true for a
// property of strings, which only the v flag and \p allow.
func (c *regExpChecker) checkProperty(negated bool) (ofStrings bool) {
	pos := c.pos + 1
	if c.charAt(pos) == '{' {
		pos++
		if end := c.index('}', pos); end >= 0 {
			name := string(utf16.Decode(c.pattern[pos:end]))
			if isUnicodeProperty(name) {
				return false
			}
			if c.mode == regExpUnicodeSets && !negated && binaryOfStringsValues[name] {
				return true
			}
		}
	}
	if c.inClass {
		c.raise(pos, msgRegExpInvalidClassPropertyName)
	}
	c.raise(pos, msgRegExpInvalidPropertyName)
	return false
}

func isUnicodeProperty(expression string) bool {
	for i := range expression {
		if expression[i] != '=' {
			continue
		}
		switch expression[:i] {
		case "gc", "General_Category":
			return generalCategoryValues[expression[i+1:]]
		case "sc", "Script", "scx", "Script_Extensions":
			return scriptValues[expression[i+1:]]
		}
		return false
	}
	return generalCategoryValues[expression] || binaryValues[expression]
}
