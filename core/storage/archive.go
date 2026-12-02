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
