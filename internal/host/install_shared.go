package host

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"agenttricks/internal/dirs"
)

// sharedFrom reports whether the file at path is already installed by another integration and
// reached here through a shared link that ax account made: an account directory's agents folder
// links to the default one, which holds the same reviewer file. Such a file is neither written
// nor recorded, so removing this integration leaves the one that owns it intact.
//
// Anything else keeps the refusal to overwrite: a file that differs, or one behind a link ax did
// not make, may be the user's.
func sharedFrom(root *os.Root, p integration, path string, info os.FileInfo, want string) bool {
	if _, linked := p.linked[path]; !linked {
		return false
	}
	if same, err := matchesDigest(root, path, info, want); err != nil || !same {
		return false
	}
	return throughAccountLink(p, path)
}

// throughAccountLink reports whether path reaches its directory through a shared link ax
// account made.
func throughAccountLink(p integration, path string) bool {
	declared, linked := p.linked[path]
	return linked && madeByAccountLink(declared)
}

// madeByAccountLink reports whether a directory above path is one of the shared links ax account
// recorded in a receipt. The receipts are JSON in ax's accounts state area; only the link paths
// are read here, because package login, which writes them, depends on this package.
func madeByAccountLink(path string) bool {
	dir, err := dirs.StateOf(dirs.Accounts)
	if err != nil {
		return false
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	var links []string
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			continue // a receipt that cannot be read vouches for nothing
		}
		var receipt struct {
			Links []struct {
				Path string `json:"path"`
			} `json:"links"`
		}
		if json.Unmarshal(data, &receipt) != nil {
			continue
		}
		for _, link := range receipt.Links {
			links = append(links, filepath.Clean(link.Path))
		}
	}
	for ancestor := filepath.Dir(filepath.Clean(path)); filepath.Dir(ancestor) != ancestor; ancestor = filepath.Dir(ancestor) {
		for _, link := range links {
			if link == ancestor {
				return true
			}
		}
	}
	return false
}
