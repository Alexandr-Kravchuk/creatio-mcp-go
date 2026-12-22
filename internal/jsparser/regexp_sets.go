package jsparser

// classContent tells what an operand of a class with the v flag can match.
type classContent uint8

const (
	contentNone classContent = iota
	contentCharacters
	// contentStrings is an operand that can match more or less than one character, which [^...] forbids.
	contentStrings
)

// checkSetClass reads a class of a regular expression with the v flag, where classes nest and "--" and
// "&&" subtract and intersect them. It stops at the "]".
func (c *regExpChecker) checkSetClass() {
	start := c.pos
	c.pos++
	c.inClass = true
	c.checkSetBody(start)
	c.inClass = false
}

func (c *regExpChecker) checkSetBody(start int) classContent {
	negated := c.eat('^')
	content := c.checkSetExpression()
	if negated && content == contentStrings {
		c.raise(start, msgRegExpNegatedCharacterClassWithStrings)
	}
	return content
}

func (c *regExpChecker) eat(char int) bool {
	if c.charAt(c.pos) != char {
		return false
	}
	c.pos++
	return true
}

func (c *regExpChecker) eatTwice(char int) bool {
	if c.charAt(c.pos) != char || c.charAt(c.pos+1) != char {
		return false
	}
	c.pos += 2
	return true
}

func (c *regExpChecker) checkSetExpression() classContent {
	content := contentCharacters
	// "--" and "&&" are allowed only after the first operand, and not after a range.
	for first := true; ; first = false {
		if c.charAt(c.pos) == ']' {
			return content
		}
		isRange, subtracts := false, false
		if char, ok := c.eatSetCharacter(); ok {
			isRange, subtracts = c.checkSetRange(char)
		} else {
			operand := c.eatSetOperand()
			if operand == contentNone {
				c.raiseInSet()
			}
			if operand == contentStrings {
				content = contentStrings
			}
			subtracts = c.eatDashes()
		}
		if !subtracts && c.eatTwice('&') {
			if !first || isRange {
				c.raise(c.pos-2, msgRegExpInvalidClassSetOperation)
			}
			return c.checkIntersection(content)
		}
		if subtracts || c.eatTwice('-') {
			if !first || isRange {
				c.raise(c.pos-2, msgRegExpInvalidClassSetOperation)
			}
			c.checkSubtraction()
			return content
		}
	}
}

// eatDashes reads "--" after an operand that cannot start a range, so that a single "-" is an error.
func (c *regExpChecker) eatDashes() bool {
	if !c.eat('-') {
		return false
	}
	if !c.eat('-') {
		c.raise(c.pos, msgRegExpInvalidCharacterClass)
	}
	return true
}

// checkSetRange reads the rest of a range that starts with char, if there is one, and "--" after it.
func (c *regExpChecker) checkSetRange(char int) (isRange, subtracts bool) {
	if !c.eat('-') {
		return false, false
	}
	pos := c.pos
	if c.eat('-') {
		return false, true
	}
	end, ok := c.eatSetCharacter()
	if !ok {
		if c.eatSetOperand() == contentNone {
			c.raiseInSet()
		}
		c.raise(pos, msgRegExpInvalidCharacterClass)
	}
	if char > end {
		c.raise(pos, msgRegExpRangeOutOfOrderCharacterClass)
	}
	return true, c.eatDashes()
}

func (c *regExpChecker) checkIntersection(content classContent) classContent {
	for c.charAt(c.pos) != '&' {
		if _, ok := c.eatSetCharacter(); !ok {
			operand := c.eatSetOperand()
			if operand == contentNone {
				break
			}
			if operand != contentStrings {
				content = contentCharacters
			}
		}
		if !c.eatTwice('&') {
			c.endSetOperation()
			return content
		}
	}
	c.raiseInSet()
	return contentNone
}

func (c *regExpChecker) checkSubtraction() {
	for {
		if _, ok := c.eatSetCharacter(); !ok && c.eatSetOperand() == contentNone {
			c.raiseInSet()
		}
		if !c.eatTwice('-') {
			c.endSetOperation()
			return
		}
	}
}

func (c *regExpChecker) endSetOperation() {
	switch char := c.charAt(c.pos); {
	case char == ']':
	case char < 0:
		c.raise(c.pos, msgRegExpUnterminatedCharacterClass)
	default:
		c.raise(c.pos, msgRegExpInvalidClassSetOperation)
	}
}

// raiseInSet refuses the character no operand starts with.
func (c *regExpChecker) raiseInSet() {
	switch char := c.charAt(c.pos); {
	case char == '\\':
		c.raise(c.pos, msgRegExpInvalidEscape)
	case char >= 0:
		c.raise(c.pos, msgRegExpInvalidCharacterInClass)
	}
	c.raise(c.pos, msgRegExpUnterminatedCharacterClass)
}

// eatSetOperand reads an escape that stands for many characters, \q{...} or a nested class.
func (c *regExpChecker) eatSetOperand() classContent {
	start := c.pos
	if c.charAt(c.pos) == '\\' {
		switch char := c.charAt(c.pos + 1); char {
		case 'D', 'S', 'W', 'd', 's', 'w':
			c.pos += 2
			return contentCharacters
		case 'P', 'p':
			c.pos++
			ofStrings := c.checkProperty(char == 'P')
			c.pos = c.index('}', c.pos) + 1
			if ofStrings {
				return contentStrings
			}
			return contentCharacters
		case 'q':
			c.pos += 2
			return c.checkStrings(start)
		}
	}
	if !c.eat('[') {
		return contentNone
	}
	c.t.enter()
	content := c.checkSetBody(start)
	c.t.leave()
	c.pos++
	return content
}

// checkStrings reads the strings of \q{abc|d}; start is the place of the backslash.
func (c *regExpChecker) checkStrings(start int) classContent {
	if !c.eat('{') {
		c.raise(start, msgRegExpInvalidEscape)
	}
	content := contentCharacters
	for more := true; more; more = c.eat('|') {
		length := 0
		for {
			if _, ok := c.eatSetCharacter(); !ok {
				break
			}
			length++
		}
		if length != 1 {
			content = contentStrings
		}
	}
	if !c.eat('}') {
		if c.charAt(c.pos) == '\\' {
			c.raise(c.pos, msgRegExpInvalidEscape)
		}
		c.raise(c.pos, msgRegExpInvalidCharacterInClass)
	}
	return content
}

// eatSetCharacter reads a single character or an escape for one.
func (c *regExpChecker) eatSetCharacter() (char int, ok bool) {
	char = codePointAt(c.pattern, c.pos, len(c.pattern))
	if char == '\\' {
		return c.eatSetEscape()
	}
	switch char {
	case '(', ')', '-', '/', '[', ']', '{', '|', '}':
		return 0, false
	}
	if char < 0 {
		return 0, false
	}
	if char == c.charAt(c.pos+1) && isReservedTwice(char) {
		c.raise(c.pos, msgRegExpInvalidClassSetOperation)
	}
	c.pos += unitCount(char)
	return char, true
}

// isReservedTwice tells whether two of a sign are kept for later versions of the language.
func isReservedTwice(char int) bool {
	switch char {
	case '!', '#', '$', '%', '&', '*', '+', ',', '.', ':', ';', '<', '=', '>', '?', '@', '^', '`', '~':
		return true
	}
	return false
}

func (c *regExpChecker) eatSetEscape() (char int, ok bool) {
	start := c.pos
	next := c.charAt(c.pos + 1)
	switch {
	case next == 'u' || next == 'x' || next == 'c' || next == '0':
		c.pos++
		char, ok = c.readCharacterEscape(start), true
		c.pos++
		return char, ok
	case next >= '1' && next <= '7':
		c.raise(start, msgRegExpInvalidDecimalEscape)
	case next == '8' || next == '9':
		c.raise(start, msgRegExpInvalidEscape)
	}
	if char, ok = simpleEscape(next, true); !ok {
		switch next {
		case '!', '#', '%', '&', ',', ':', ';', '<', '=', '>', '@', '`', '~':
			char, ok = next, true
		}
	}
	if ok {
		c.pos += 2
	}
	return char, ok
}
