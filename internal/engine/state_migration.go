package engine

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

const migrationFile = "legacy-migration.json"

var legacyStateFiles = []string{
	".cloud-torrent/state.json",
	".torrent.db",
	".torrent.db-wal",
	".torrent.db-shm",
	".torrent.db-journal",
	".torrent.bolt.db",
}

type migrationEntry struct {
	Source   string `json:"source"`
	Size     int64  `json:"size"`
	Modified int64  `json:"modified"`
	SHA256   string `json:"sha256"`
}

type stateMigration struct {
	Version           int              `json:"version"`
	DownloadDirectory string           `json:"downloadDirectory"`
	Complete          bool             `json:"complete"`
	Files             []migrationEntry `json:"files"`
}

func openStateFile(path string) (*os.File, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s must be a regular file, not a symlink", path)
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	actual, err := file.Stat()
	if err != nil || !os.SameFile(info, actual) {
		return nil, errors.Join(fmt.Errorf("state file changed while opening %s", path), err, file.Close())
	}
	return file, nil
}

func readStateFile(path string) ([]byte, error) {
	file, err := openStateFile(path)
	if err != nil {
		return nil, err
	}
	data, err := io.ReadAll(file)
	return data, errors.Join(err, file.Close())
}

func writeStateFile(directory, name string, data []byte, replace bool) error {
	file, err := os.CreateTemp(directory, ".state-")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if _, err = file.Write(data); err == nil {
		err = file.Sync()
	}
	if err = errors.Join(err, file.Close()); err != nil {
		return err
	}
	destination := filepath.Join(directory, name)
	err = publishStateFile(file.Name(), destination, replace)
	if err != nil {
		return err
	}
	return syncStateDirectory(directory)
}

func inspectMigrationFile(root, name string) (migrationEntry, error) {
	entry := migrationEntry{Source: name}
	file, err := openStateFile(filepath.Join(root, name))
	if err != nil {
		return entry, err
	}
	before, err := file.Stat()
	if err != nil {
		return entry, errors.Join(err, file.Close())
	}
	hash := sha256.New()
	size, err := io.Copy(hash, file)
	after, statErr := file.Stat()
	err = errors.Join(err, statErr, file.Close())
	if err != nil {
		return entry, err
	}
	if size != before.Size() || before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) {
		return entry, fmt.Errorf("legacy state changed during inspection: %s", name)
	}
	entry.Size, entry.Modified = size, before.ModTime().UnixNano()
	entry.SHA256 = hex.EncodeToString(hash.Sum(nil))
	return entry, nil
}

func saveMigration(directory string, migration stateMigration, replace bool) error {
	data, err := json.Marshal(migration)
	if err != nil {
		return err
	}
	return writeStateFile(directory, migrationFile, append(data, '\n'), replace)
}

func migrationTarget(name, downloadDirectory string) string {
	if name == ".cloud-torrent/state.json" {
		return "state.json"
	}
	hash := sha256.Sum256([]byte(downloadDirectory))
	return filepath.Join("pieces", hex.EncodeToString(hash[:]), filepath.Base(name))
}

func preparePieceStateDirectory(directory, downloadDirectory string) (string, error) {
	parent, err := prepareStateDirectory(filepath.Join(directory, "pieces"))
	if err != nil {
		return "", err
	}
	hash := sha256.Sum256([]byte(downloadDirectory))
	return prepareStateDirectory(filepath.Join(parent, hex.EncodeToString(hash[:])))
}

func validateMigration(migration stateMigration) error {
	if migration.Version != 1 || !filepath.IsAbs(migration.DownloadDirectory) {
		return errors.New("invalid legacy state migration journal")
	}
	seen := make(map[string]bool)
	for _, entry := range migration.Files {
		known := false
		for _, name := range legacyStateFiles {
			known = known || entry.Source == name
		}
		hash, err := hex.DecodeString(entry.SHA256)
		if !known || seen[entry.Source] || entry.Size < 0 || err != nil || len(hash) != sha256.Size {
			return errors.New("invalid file in legacy state migration journal")
		}
		seen[entry.Source] = true
	}
	return nil
}

func migrateLegacyState(directory, downloadDirectory string) error {
	var migration stateMigration
	data, err := readStateFile(filepath.Join(directory, migrationFile))
	if err == nil {
		if err := json.Unmarshal(data, &migration); err != nil {
			return fmt.Errorf("read migration journal: %w", err)
		}
		if err := validateMigration(migration); err != nil {
			return err
		}
		if migration.Complete {
			if migration.DownloadDirectory == downloadDirectory {
				for _, name := range legacyStateFiles {
					if _, err := os.Lstat(filepath.Join(downloadDirectory, name)); err == nil {
						return fmt.Errorf("legacy state reappeared after migration: %s; stop older servers and resolve the conflict", name)
					} else if !errors.Is(err, os.ErrNotExist) {
						return err
					}
				}
			}
			return nil
		}
		if migration.DownloadDirectory != downloadDirectory {
			return errors.New("finish the pending state migration before changing the download directory")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	} else {
		legacyDirectory := filepath.Join(downloadDirectory, ".cloud-torrent")
		if info, err := os.Lstat(legacyDirectory); err == nil {
			if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
				return errors.New("legacy torrent state directory must be a real directory")
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		migration = stateMigration{Version: 1, DownloadDirectory: downloadDirectory, Files: []migrationEntry{}}
		for _, name := range legacyStateFiles {
			entry, err := inspectMigrationFile(downloadDirectory, name)
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				return err
			}
			if _, err := os.Lstat(filepath.Join(directory, migrationTarget(name, downloadDirectory))); err == nil {
				return fmt.Errorf("legacy state destination already exists: %s; resolve the conflict before starting", filepath.Base(name))
			} else if !errors.Is(err, os.ErrNotExist) {
				return err
			}
			migration.Files = append(migration.Files, entry)
		}
		if records, err := loadState(legacyDirectory, downloadDirectory); err != nil {
			return err
		} else if err := validateRecords(records); err != nil {
			return err
		}
		if err := saveMigration(directory, migration, false); err != nil {
			return err
		}
	}
	if info, err := os.Lstat(filepath.Join(downloadDirectory, ".cloud-torrent")); err == nil {
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return errors.New("legacy torrent state directory must be a real directory")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if _, err := preparePieceStateDirectory(directory, downloadDirectory); err != nil {
		return err
	}
	for _, entry := range migration.Files {
		destination, err := inspectMigrationFile(directory, migrationTarget(entry.Source, downloadDirectory))
		if err == nil {
			if destination.Size != entry.Size || destination.SHA256 != entry.SHA256 {
				return fmt.Errorf("migration destination differs from its journal: %s", entry.Source)
			}
			continue
		}
		if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err := copyMigrationFile(directory, downloadDirectory, entry); err != nil {
			return err
		}
	}
	// Every copy is durably published before any legacy source is removed.
	for _, entry := range migration.Files {
		current, err := inspectMigrationFile(downloadDirectory, entry.Source)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if current != entry {
			return fmt.Errorf("legacy state changed before cleanup: %s", entry.Source)
		}
		source := filepath.Join(downloadDirectory, entry.Source)
		if err := os.Remove(source); err != nil {
			return err
		}
		if err := syncStateDirectory(filepath.Dir(source)); err != nil {
			return err
		}
	}
	migration.Complete = true
	return saveMigration(directory, migration, true)
}

func copyMigrationFile(directory, sourceRoot string, entry migrationEntry) error {
	source, err := openStateFile(filepath.Join(sourceRoot, entry.Source))
	if err != nil {
		return err
	}
	before, err := source.Stat()
	if err != nil {
		return errors.Join(err, source.Close())
	}
	target, err := os.CreateTemp(directory, ".migration-")
	if err != nil {
		return errors.Join(err, source.Close())
	}
	defer os.Remove(target.Name())
	hash := sha256.New()
	size, copyErr := io.Copy(io.MultiWriter(target, hash), source)
	after, statErr := source.Stat()
	err = errors.Join(copyErr, statErr, source.Close(), target.Sync(), target.Close())
	if err != nil {
		return err
	}
	if size != entry.Size || hex.EncodeToString(hash.Sum(nil)) != entry.SHA256 ||
		before.ModTime().UnixNano() != entry.Modified || !before.ModTime().Equal(after.ModTime()) {
		return fmt.Errorf("legacy state changed while copying: %s", entry.Source)
	}
	destination := filepath.Join(directory, migrationTarget(entry.Source, sourceRoot))
	if err := publishStateFile(target.Name(), destination, false); err != nil {
		return err
	}
	return syncStateDirectory(filepath.Dir(destination))
}
