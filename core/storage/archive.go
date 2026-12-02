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
