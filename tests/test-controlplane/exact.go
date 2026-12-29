package main

// Expectations that also fail on a surplus key or a surplus resource. assertResources matches maps as subsets, so a key
// that nobody named stays unseen.

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

// anyValue is a value that has to be there but isn't pinned: the chart versions that Renovate updates.
type anyValue struct{}

// exact is value, with the complete set of keys pinned on every map in it.
func exact(value any) any {
	switch v := value.(type) {
	case obj:
		out := obj{"(sort(keys(@)))": sortedKeys(v)}
		for key, val := range v {
			if val == (anyValue{}) {
				out["(length("+key+") > `0`)"] = true
				continue
			}
			out[key] = exact(val)
		}
		return out
	case list:
		out := make(list, 0, len(v))
		for _, val := range v {
			out = append(out, exact(val))
		}
		return out
	case string, bool, int:
		return v
	default:
		// Another type of map or list would go through with its keys unpinned.
		panic(fmt.Sprintf("exact: unexpected type %T", value))
	}
}

// identity is the metadata of a composed resource. An expectation is matched by its annotations, but a surplus one
// doesn't break the match, so their keys are pinned beside them.
func identity(name, namespace string, annotations obj) obj {
	return obj{
		"name":                      name,
		"namespace":                 namespace,
		"annotations":               annotations,
		"(sort(keys(annotations)))": sortedKeys(annotations),
	}
}

// sortedKeys is never nil: an empty map has an empty list of keys, not null.
func sortedKeys(m obj) []string {
	keys := slices.AppendSeq(make([]string, 0, len(m)), maps.Keys(m))
	slices.Sort(keys)
	return keys
}

// resourceRefs is the XR's spec.crossplane.resourceRefs for exactly these resources, in the order Crossplane writes
// them. A list matches only as a whole, so a resource too many and one too few both fail.
func resourceRefs(refs []ref) list {
	sorted := slices.SortedFunc(slices.Values(refs), func(a, b ref) int {
		return strings.Compare(a.apiVersion+a.kind+a.name, b.apiVersion+b.kind+b.name)
	})
	out := make(list, 0, len(sorted))
	for _, r := range sorted {
		out = append(out, obj{"apiVersion": r.apiVersion, "kind": r.kind, "name": r.name})
	}
	return out
}
