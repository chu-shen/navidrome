package core

import (
	"context"
	"path/filepath"

	"github.com/navidrome/navidrome/core/storage"
	"github.com/navidrome/navidrome/log"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/metadata"
)

type InspectOutput struct {
	File       string           `json:"file"`
	RawTags    model.RawTags    `json:"rawTags"`
	MappedTags *model.MediaFile `json:"mappedTags,omitempty"`
}

func Inspect(ctx context.Context, filePath string, lib model.Library, folderId string) (*InspectOutput, error) {
	root, file := storageRoot(lib, filePath)

	s, err := storage.For(root)
	if err != nil {
		return nil, err
	}

	fs, err := s.FS()
	if err != nil {
		return nil, err
	}

	tags, err := fs.ReadTags(file)
	if err != nil {
		return nil, err
	}

	tag, ok := tags[file]
	if !ok {
		log.Error(ctx, "Could not get tags for path", "path", filePath)
		return nil, model.ErrNotFound
	}

	md := metadata.New(scannerPath(lib, filePath), tag)
	result := &InspectOutput{
		File:       filePath,
		RawTags:    tags[file].Tags,
		MappedTags: new(md.ToMediaFile(ctx, lib, folderId)),
	}

	return result, nil
}

// storageRoot returns the filesystem root and the path relative to it. An archive member has
// no directory of its own on disk, so it can only be read through its library.
func storageRoot(lib model.Library, filePath string) (root, relPath string) {
	rel := scannerPath(lib, filePath)
	if lib.Path != "" && rel != filePath && storage.IsArchivePath(rel) {
		return lib.Path, rel
	}
	root, relPath = filepath.Split(filePath)
	return root, relPath
}

// scannerPath returns the path the scanner uses for the file (relative to its library), so
// folder-based PIDs match the DB. Files outside the library keep their absolute path.
func scannerPath(lib model.Library, filePath string) string {
	absPath, err := filepath.Abs(filePath)
	if err != nil || lib.Path == "" {
		return filePath
	}
	return model.LibraryRelativePath(lib.Path, absPath)
}
