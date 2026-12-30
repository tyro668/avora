//go:build darwin || linux

package macarchive

import (
	"archive/zip"
	"io/fs"
	"path"
	"strings"
)

const (
	bundle   = "Avora.app"
	maxDepth = 32
	maxHops  = 8 // also enforced by os.Root.Stat
)

// The release's bundle paths are ASCII. Do not try to approximate APFS and
// HFS+ normalization, case folding or the Finder's ':' aliases on another OS.
func validPart(part string) bool {
	if part == "" || len(part) > 255 || strings.Trim(part, " ") != part || strings.HasSuffix(part, ".") ||
		strings.HasPrefix(part, "._") || strings.EqualFold(part, "__MACOSX") {
		return false
	}
	for _, c := range part {
		if c < ' ' || c > '~' || c == '\\' || c == ':' || c == '/' {
			return false
		}
	}
	return true
}

type node struct {
	name     string
	parent   *node
	children map[string]*node // non-nil only for directories; keys are case folded
	file     *zip.File        // nil for implicit directories
	target   string           // original relative symlink text
	resolved *node
	visiting bool
	visits   int
	height   int
}

type tree struct {
	dirs  []*node // parents first
	files []*node
	links []*node
}

// Build the complete namespace before writing. A late explicit directory is
// fine, but no entry can replace a parent or be written through a link.
func plan(entries []*zip.File) (*tree, error) {
	root := &node{name: bundle, children: make(map[string]*node)}
	t := &tree{dirs: []*node{root}}
	for _, f := range entries {
		parts := strings.Split(strings.TrimSuffix(f.Name, "/"), "/")
		if parts[0] != bundle || len(parts) > maxDepth {
			return nil, errInvalid
		}
		cur := root
		for i := 1; i < len(parts); i++ {
			part := parts[i]
			if !validPart(part) || cur.children == nil {
				return nil, errInvalid
			}
			key := strings.ToLower(part)
			child := cur.children[key]
			if child == nil {
				child = &node{name: cur.name + "/" + part, parent: cur}
				cur.children[key] = child
				if i+1 < len(parts) || f.Mode().IsDir() {
					if len(t.dirs) >= maxEntries {
						return nil, errInvalid
					}
					child.children = make(map[string]*node)
					t.dirs = append(t.dirs, child)
				}
			} else if path.Base(child.name) != part {
				return nil, errInvalid
			}
			cur = child
		}
		if cur.file != nil || (cur.children != nil) != f.Mode().IsDir() {
			return nil, errInvalid
		}
		cur.file = f
		switch f.Mode().Type() {
		case fs.ModeSymlink:
			if len(t.links) >= maxLinks {
				return nil, errInvalid
			}
			var text strings.Builder
			if err := copyEntry(&text, f); err != nil {
				return nil, err
			}
			cur.target = text.String()
			t.links = append(t.links, cur)
		case 0:
			t.files = append(t.files, cur)
		}
	}
	for _, link := range t.links {
		hops := maxHops
		link.resolved = resolve(link, &hops)
		if link.resolved == nil {
			return nil, errInvalid
		}
	}
	if len(t.files) == 0 || !root.checkGraph(0) {
		return nil, errInvalid
	}
	return t, nil
}

// Follow links component-by-component in the planned tree, not on the host.
// Permit leading ../ inside the bundle, but never cancel a path component
// against ..: that would be incorrect for e.g. Versions/Current/../X.
func resolve(link *node, hops *int) *node {
	if *hops == 0 {
		return nil
	}
	*hops -= 1
	cur := link.parent
	target := link.target
	for strings.HasPrefix(target, "../") {
		cur = cur.parent
		if cur == nil {
			return nil
		}
		target = target[3:]
	}
	for part := range strings.SplitSeq(target, "/") {
		if !validPart(part) {
			return nil
		}
		cur = cur.children[strings.ToLower(part)]
		if cur == nil || path.Base(cur.name) != part {
			return nil
		}
		if cur.target != "" {
			cur = resolve(cur, hops)
			if cur == nil {
				return nil
			}
		}
	}
	return cur
}

// A link to a real directory can still close a traversal cycle (A/toB and
// B/toA). Also bound the work for a subsequent verifier following aliases.
func (n *node) checkGraph(depth int) bool {
	if n.visiting || depth > 2*maxDepth {
		return false
	}
	if n.visits > 0 {
		return depth+n.height <= 2*maxDepth
	}
	n.visiting = true
	n.visits = 1
	for _, child := range n.children {
		if child.resolved != nil {
			child = child.resolved
		}
		if !child.checkGraph(depth + 1) {
			return false
		}
		n.height = max(n.height, 1+child.height)
		n.visits += child.visits
		if n.visits > 16*maxEntries {
			return false
		}
	}
	n.visiting = false
	return true
}
