package database

import (
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"

	"feldrise.com/balade/database/dbmodel"
	"feldrise.com/balade/pkg/images"
	"gorm.io/gorm"
)

// storedImages are the images stored by the API: the covers of the rambles
// and the avatars of the guides.
var storedImages = []struct {
	model      any
	table      string
	column     string
	entityType string
	maxWidth   int
}{
	{&dbmodel.Ramble{}, "rambles", "cover_image", "ramble", images.CoverMaxWidth},
	{&dbmodel.Guide{}, "guides", "avatar", "guide", images.AvatarMaxWidth},
}

// ShrinkStoredImages shrinks the stored images wider than the images shrunk
// at upload (see images.Shrink), stored before they were. It runs at every
// startup and leaves the images narrow enough alone. An image that cannot be
// shrunk is logged and left as is.
func ShrinkStoredImages(database *gorm.DB, dataPath string) error {
	for _, stored := range storedImages {
		var rows []struct {
			ID       uint
			Filename string
		}
		err := database.Unscoped().Table(stored.table).
			Select("id, " + stored.column + " AS filename").
			Where(stored.column + " IS NOT NULL AND " + stored.column + " <> ''").
			Scan(&rows).Error
		if err != nil {
			return err
		}

		for _, row := range rows {
			directory := filepath.Join(dataPath, "uploads", stored.entityType, fmt.Sprint(row.ID))
			filename, err := shrinkStoredImage(directory, row.Filename, stored.maxWidth)
			if err != nil {
				log.Printf("Failed to shrink the image %s of %s %d: %v", row.Filename, stored.entityType, row.ID, err)
				continue
			}
			if filename == row.Filename {
				continue
			}

			err = database.Unscoped().Model(stored.model).Where("id = ?", row.ID).UpdateColumn(stored.column, filename).Error
			if err != nil {
				return err
			}
			if err := os.Remove(filepath.Join(directory, row.Filename)); err != nil {
				log.Printf("Failed to remove the image %s of %s %d once shrunk: %v", row.Filename, stored.entityType, row.ID, err)
			}
			log.Printf("Shrank the image of %s %d", stored.entityType, row.ID)
		}
	}
	return nil
}

// shrinkStoredImage shrinks the image filename of directory when it is wider
// than maxWidth, into a JPEG of the same name with the .jpg extension. It
// returns the name of the image, unchanged when the image is narrow enough or
// missing.
func shrinkStoredImage(directory string, filename string, maxWidth int) (string, error) {
	data, err := os.ReadFile(filepath.Join(directory, filename))
	if errors.Is(err, fs.ErrNotExist) {
		return filename, nil
	}
	if err != nil {
		return filename, err
	}

	width, err := images.Width(data)
	if err != nil {
		return filename, err
	}
	if width <= maxWidth {
		return filename, nil
	}

	shrunk, err := images.Shrink(data, maxWidth)
	if err != nil {
		return filename, err
	}

	jpegFilename := strings.TrimSuffix(filename, filepath.Ext(filename)) + ".jpg"
	if err := os.WriteFile(filepath.Join(directory, jpegFilename), shrunk, 0644); err != nil {
		return filename, err
	}
	return jpegFilename, nil
}
