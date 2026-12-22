package creatio

import (
	"fmt"
	"slices"
	"unicode/utf16"
)

// clio's PageParentNameValidation: the parentName of every insert and move in a web diff must name an element
// the diff defines or one the caller lists in known-containers (the page's inherited elements).

const (
	pageParentUnverifiedHint = " Supply known-containers from the page's inherited bundle to verify template parents."
	// clio compares at most this many known names, each cut to pageParentDistanceUnits UTF-16 units.
	pageParentClosestCandidates = 512
	pageParentDistanceUnits     = 256
)

// pageParentSet is a HashSet<string> with .NET's enumeration order: entries in slot order, a removed slot
// reused by the next add (last freed, first reused). The order decides which names clio's closest-name hint
// considers when there are more than 512.
type pageParentSet struct {
	slots []string
	used  []bool
	index map[string]int
	free  []int
}

func newPageParentSet() *pageParentSet { return &pageParentSet{index: map[string]int{}} }

func (s *pageParentSet) add(value string) {
	if _, ok := s.index[value]; ok {
		return
	}
	if n := len(s.free); n > 0 {
		slot := s.free[n-1]
		s.free = s.free[:n-1]
		s.slots[slot], s.used[slot], s.index[value] = value, true, slot
		return
	}
	s.slots, s.used = append(s.slots, value), append(s.used, true)
	s.index[value] = len(s.slots) - 1
}

func (s *pageParentSet) remove(value string) {
	if slot, ok := s.index[value]; ok {
		delete(s.index, value)
		s.used[slot] = false
		s.free = append(s.free, slot)
	}
}

func (s *pageParentSet) has(value string) bool {
	_, ok := s.index[value]
	return ok
}

func (s *pageParentSet) values() []string {
	values := make([]string, 0, len(s.index))
	for slot, value := range s.slots {
		if s.used[slot] {
			values = append(values, value)
		}
	}
	return values
}

// pageParentNames adds every string "name" of an object anywhere in the tree, depth first: an object's own
// name before its properties' values (clio's Names/Collect).
func pageParentNames(node *jnode, names *pageParentSet) {
	if node.isObject() {
		if name := node.get("name"); name != nil && name.kind == jkString {
			names.add(name.text)
		}
		for _, key := range node.keys {
			pageParentNames(node.props[key], names)
		}
	}
	if node.isArray() {
		for _, item := range node.items {
			pageParentNames(item, names)
		}
	}
}

// pageParentDiagnostic is clio's Diagnostic: the closest of the first 512 known names other than the child,
// by edit distance over the first 256 UTF-16 units, ties broken by ordinal order.
func pageParentDiagnostic(child *string, parent string, known []string) string {
	message := fmt.Sprintf("Element '%s' has unresolved parentName '%s'.", pageCheckOr(child), parent)
	target := pageParentUnits(parent)
	var closest []uint16
	closestDistance, considered := 0, 0
	for _, name := range known {
		if name == "" || child != nil && name == *child {
			continue
		}
		if considered == pageParentClosestCandidates {
			break
		}
		considered++
		units := utf16.Encode([]rune(name))
		distance := pageParentDistance(target, units[:min(len(units), pageParentDistanceUnits)])
		if closest == nil || distance < closestDistance || distance == closestDistance && slices.Compare(units, closest) < 0 {
			closest, closestDistance = units, distance
		}
	}
	if closest == nil {
		return message
	}
	return message + fmt.Sprintf(" Closest known element: '%s'.", string(utf16.Decode(closest)))
}

func pageParentUnits(text string) []uint16 {
	units := utf16.Encode([]rune(text))
	return units[:min(len(units), pageParentDistanceUnits)]
}

// pageParentDistance is clio's single-row Levenshtein distance.
func pageParentDistance(left, right []uint16) int {
	row := make([]int, len(right)+1)
	for index := range row {
		row[index] = index
	}
	for i := 1; i <= len(left); i++ {
		diagonal := row[0]
		row[0] = i
		for j := 1; j <= len(right); j++ {
			old := row[j]
			cost := 1
			if left[i-1] == right[j-1] {
				cost = 0
			}
			row[j] = min(row[j]+1, row[j-1]+1, diagonal+cost)
			diagonal = old
		}
	}
	return row[len(right)]
}
