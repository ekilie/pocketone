package main

// Extension blog posts: ext/<name>/blog/*.md are posts on the pocketone.dev blog, /blog/<file name>, copied into
// (main)/blog beside the hand-written ones (only files sync wrote are ever removed there).

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const blogOut = "site/pb_pages/(main)/blog"

// loadBlog lists ext/<name>/blog/*.md (file names).
func loadBlog(root string, p *extension) {
	entries, err := os.ReadDir(filepath.Join(root, "ext", p.Name, "blog"))
	if err != nil {
		return
	}
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".md") {
			p.blog = append(p.blog, e.Name())
		}
	}
}

// addBlogPages adds every extension's blog posts to pages (repo path -> site URL).
func addBlogPages(m *manifest, pages map[string]string) {
	for _, p := range m.Extensions {
		for _, f := range p.blog {
			pages["ext/"+p.Name+"/blog/"+f] = "/blog/" + strings.TrimSuffix(f, ".md")
		}
	}
}

// blogFiles returns the generated posts: repo path -> content.
func blogFiles(root string, m *manifest, rw *rewriter) (map[string]string, error) {
	out := map[string]string{}
	var broken []string
	for _, p := range m.Extensions {
		for _, f := range p.blog {
			src := "ext/" + p.Name + "/blog/" + f
			raw, err := os.ReadFile(filepath.Join(root, src))
			if err != nil {
				return nil, err
			}
			dst := blogOut + "/" + f
			if have, err := os.ReadFile(filepath.Join(root, dst)); err == nil && !strings.Contains(string(have), generatedPrefix) {
				return nil, fmt.Errorf("%s: %s is a hand-written post with the same name", src, dst)
			}
			body, bad := rw.sitePage(src, string(raw))
			broken = append(broken, bad...)
			out[dst] = withSource(body, src)
		}
	}
	if len(broken) > 0 {
		sort.Strings(broken)
		return nil, fmt.Errorf("broken links in extension blog posts:\n  %s", strings.Join(broken, "\n  "))
	}
	return out, nil
}
