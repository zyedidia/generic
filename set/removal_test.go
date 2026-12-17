package set_test

import (
	"fmt"
	"reflect"
	"sort"
	"testing"

	g "github.com/zyedidia/generic"
	"github.com/zyedidia/generic/set"
)

func assertKeys(t *testing.T, s set.SetOf[int], want map[int]bool) {
	t.Helper()
	var keys []int
	if wrapped, ok := s.(set.Set[int]); ok {
		keys = wrapped.Keys()
	} else {
		s.Each(func(k int) { keys = append(keys, k) })
	}
	sort.Ints(keys)
	expected := make([]int, 0, len(want))
	for k := range want {
		expected = append(expected, k)
	}
	sort.Ints(expected)
	if len(keys) != len(expected) || (len(keys) > 0 && !reflect.DeepEqual(keys, expected)) || s.Size() != len(expected) {
		t.Fatalf("keys=%v size=%d; want %v", keys, s.Size(), expected)
	}
	for k := range want {
		if !s.Has(k) {
			t.Fatalf("missing key %d", k)
		}
	}
}

func keyModel(keys ...int) map[int]bool {
	m := make(map[int]bool)
	for _, k := range keys {
		m[k] = true
	}
	return m
}

func TestHashsetRemovalCollisions(t *testing.T) {
	for _, op := range []string{"intersection", "self difference"} {
		t.Run(op, func(t *testing.T) {
			s := set.NewHashset[int](8, g.Equals[int], func(int) uint64 { return 0 }, 1, 2)
			if op == "intersection" {
				s.InPlaceIntersection(set.NewMapset[int]())
			} else {
				s.InPlaceDifference(s)
			}
			assertKeys(t, s, keyModel())
		})
	}
}

// Check both implementations and different hash-table layouts against a Go map.
// Constant hashes exercise clusters starting at zero and wrapping the last slot;
// large initial capacities also exercise shrinking while removing keys.
func TestSetRemovalModel(t *testing.T) {
	factories := []struct {
		name string
		new  func(...int) set.Set[int]
	}{{"map", func(keys ...int) set.Set[int] { return set.NewMapset(keys...) }}}
	for _, capacity := range []uint64{8, 32, 128} {
		for _, hash := range []struct {
			name string
			fn   func(int) uint64
		}{{"collision", func(int) uint64 { return 0 }},
			{"wrap", func(int) uint64 { return capacity - 1 }},
			{"spread", func(k int) uint64 { return uint64(k) }}} {
			capacity, hash := capacity, hash
			factories = append(factories, struct {
				name string
				new  func(...int) set.Set[int]
			}{fmt.Sprintf("hash/%d/%s", capacity, hash.name), func(keys ...int) set.Set[int] {
				return set.NewHashset[int](capacity, g.Equals[int], hash.fn, keys...)
			}})
		}
	}
	cases := []struct {
		name     string
		receiver []int
		operands [][]int
	}{
		{"zero operands", []int{1, 2, 3}, nil},
		{"empty receiver", nil, [][]int{{1, 2}, {3}}},
		{"empty operand", []int{1, 2}, [][]int{nil}},
		{"disjoint", []int{1, 2, 3}, [][]int{{8, 9}}},
		{"partial", []int{1, 2, 3, 4, 5}, [][]int{{2, 4, 8}}},
		{"full", []int{1, 2, 3}, [][]int{{3, 2, 1}}},
		{"multiple", []int{1, 2, 3, 4, 5}, [][]int{{2, 3, 4, 8}, {3, 4, 5}, {4, 9}}},
		{"empty then full", []int{1, 2, 3}, [][]int{nil, {1, 2, 3}}},
		{"duplicates", []int{1, 2, 1, 3}, [][]int{{2, 2, 3}, {2, 2}}},
	}
	// Dense clusters grow the table; sparse initial tables shrink on removal.
	var many, evens, multiples []int
	for i := 0; i < 48; i++ {
		many = append(many, i)
		if i%2 == 0 {
			evens = append(evens, i)
		}
		if i%3 == 0 {
			multiples = append(multiples, i)
		}
	}
	cases = append(cases, struct {
		name     string
		receiver []int
		operands [][]int
	}{
		"resize", many, [][]int{evens, multiples},
	})
	for _, factory := range factories {
		for _, tc := range cases {
			for _, reverse := range []bool{false, true} {
				for _, operation := range []string{"intersection", "difference"} {
					t.Run(fmt.Sprintf("%s/%s/reverse=%t/%s", factory.name, tc.name, reverse, operation), func(t *testing.T) {
						keys := append([]int(nil), tc.receiver...)
						if reverse {
							for i, j := 0, len(keys)-1; i < j; i, j = i+1, j-1 {
								keys[i], keys[j] = keys[j], keys[i]
							}
						}
						original := keyModel(keys...)
						want := keyModel(keys...)
						var operands []set.SetOf[int]
						for i, ks := range tc.operands {
							// Mix storage implementations between the receiver and operands.
							operand := factories[(i+1)%len(factories)].new(ks...)
							operands = append(operands, operand)
							model := keyModel(ks...)
							for k := range want {
								if (operation == "intersection" && !model[k]) || (operation == "difference" && model[k]) {
									delete(want, k)
								}
							}
						}
						s := factory.new(keys...)
						backing := s.SetOf
						alias := s
						var derived set.Set[int]
						if operation == "intersection" {
							derived = s.Intersection(operands...)
						} else {
							derived = s.Difference(operands...)
						}
						assertKeys(t, derived, want)
						assertKeys(t, s, original)
						derived.Put(1000)
						assertKeys(t, s, original)
						if operation == "intersection" {
							s = s.InPlaceIntersection(operands...)
						} else {
							s = s.InPlaceDifference(operands...)
						}
						assertKeys(t, s, want)
						assertKeys(t, backing, want)
						assertKeys(t, alias, want)
						// Mutations through the original backing must still reach the result.
						backing.Put(1001)
						want[1001] = true
						assertKeys(t, s, want)
						s.Remove(1001)
						delete(want, 1001)
						assertKeys(t, backing, want)
						for i, operand := range operands {
							assertKeys(t, operand, keyModel(tc.operands[i]...))
						}
						if len(tc.operands) == 1 {
							s = factory.new(keys...)
							if operation == "intersection" {
								derived = s.ConstIntersection(tc.operands[0]...)
							} else {
								derived = s.ConstDifference(tc.operands[0]...)
							}
							assertKeys(t, derived, want)
							assertKeys(t, s, original)
						}
					})
				}
			}
		}
		for _, aliasKind := range []string{"self", "shallow copy", "backing"} {
			for _, operation := range []string{"intersection", "difference"} {
				t.Run(factory.name+"/alias/"+aliasKind+"/"+operation, func(t *testing.T) {
					s := factory.new(1, 2, 3, 4, 5)
					backing := s.SetOf
					copy := s
					var operand set.SetOf[int]
					switch aliasKind {
					case "self":
						operand = s
					case "shallow copy":
						operand = copy
					case "backing":
						operand = backing
					}
					// Apply a distinct operand before aliases to check their live state.
					distinct := factory.new(2, 3, 4, 9)
					if operation == "intersection" {
						result := s.InPlaceIntersection(distinct, operand, copy, backing)
						assertKeys(t, result, keyModel(2, 3, 4))
						assertKeys(t, backing, keyModel(2, 3, 4))
					} else {
						result := s.InPlaceDifference(distinct, operand, copy, backing)
						assertKeys(t, result, keyModel())
						assertKeys(t, backing, keyModel())
					}
					assertKeys(t, distinct, keyModel(2, 3, 4, 9))
					// Nonmutating operations with aliases leave every input unchanged.
					s = factory.new(1, 2, 3, 4, 5)
					if operation == "intersection" {
						assertKeys(t, s.Intersection(s, s.SetOf), keyModel(1, 2, 3, 4, 5))
					} else {
						assertKeys(t, s.Difference(s, s.SetOf), keyModel())
					}
					assertKeys(t, s, keyModel(1, 2, 3, 4, 5))
				})
			}
		}
	}
}
