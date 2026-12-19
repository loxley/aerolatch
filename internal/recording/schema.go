package recording

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
)

// DetectSchema reads only the recording header and returns its schema value.
// Callers use it to dispatch to Open or OpenTrack and must still open the file
// through the matching validator.
func DetectSchema(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	lineNo := 0
	line, _, err := readLineFrom(bufio.NewReaderSize(file, 64*1024), &lineNo)
	if len(bytes.TrimSpace(line)) == 0 {
		if errors.Is(err, io.EOF) {
			return "", ErrEmpty
		}
		if err != nil {
			return "", err
		}
		return "", errors.New("recording has no header")
	}
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	var header struct {
		Kind   string `json:"kind"`
		Schema string `json:"schema"`
	}
	if err := json.Unmarshal(line, &header); err != nil {
		return "", fmt.Errorf("line %d: invalid header: %w", lineNo, err)
	}
	if header.Kind != kindHeader {
		return "", fmt.Errorf("line %d: expected a header, found %q", lineNo, header.Kind)
	}
	return header.Schema, nil
}
