package storage

import (
	"path"
	"strings"
)

// archiveSuffixes are the container formats a library filesystem can read as a folder.
var archiveSuffixes = []string{".zip", ".rar"}

// IsArchiveName reports whether a file name has a suffix that can be read as a folder.
func IsArchiveName(name string) bool {
	for _, suffix := range archiveSuffixes {
		if strings.EqualFold(path.Ext(name), suffix) {
			return true
		}
	}
	return false
}

// IsArchivePath reports whether a library path leads into an archive, and therefore does not
// name anything the operating system can open.
func IsArchivePath(relPath string) bool {
	for part := range strings.SplitSeq(relPath, "/") {
		if IsArchiveName(part) {
			return true
		}
	}
	return false
}

// SplitArchivePath splits a library path that leads into an archive into the container's
// library path and the member's path inside it. ok is false for a path that is not a member.
func SplitArchivePath(relPath string) (archive, member string, ok bool) {
	parts := strings.Split(relPath, "/")
	for i, part := range parts {
		if !IsArchiveName(part) || i+1 >= len(parts) {
			continue
		}
		return strings.Join(parts[:i+1], "/"), strings.Join(parts[i+1:], "/"), true
	}
	return "", "", false
}
