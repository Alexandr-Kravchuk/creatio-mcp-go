package creatio

import (
	"compress/flate"
	"compress/gzip"
	"errors"
	"io"
	"os"
)

// ReadPackageArchive is the read every CompressionUtilities method of clio starts with: the unpacked bytes of a
// clio .gz stream. An empty file holds no entries and is not an error, as GZipStream reads it: cliogate answers a
// download with an empty body when the site has no such folder.
//
// GZipStream also takes a stream that is cut short for a complete one, so clio loses the missing files without a
// word; here that is an error.
func ReadPackageArchive(path string) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if info.Size() == 0 {
		return nil, nil
	}
	reader, err := gzip.NewReader(file)
	if err != nil {
		return nil, packageArchiveError(err)
	}
	data, err := io.ReadAll(reader)
	if err != nil {
		return nil, packageArchiveError(err)
	}
	return data, nil
}

// packageArchiveError is the text GZipStream raises for data that is not a gzip stream.
func packageArchiveError(err error) error {
	var corrupt flate.CorruptInputError
	if errors.Is(err, gzip.ErrHeader) || errors.Is(err, gzip.ErrChecksum) || errors.As(err, &corrupt) {
		return errors.New("The archive entry was compressed using an unsupported compression method.")
	}
	if errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) {
		return errors.New("Unexpected end of stream.")
	}
	return err
}
