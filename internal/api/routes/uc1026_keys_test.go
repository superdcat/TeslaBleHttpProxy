package routes

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// mkKeys writes the keys of the role owner in the folder "key" of the current directory.
func mkKeys() error {
	if err := os.MkdirAll(filepath.Join("key", "owner"), 0o755); err != nil {
		return err
	}
	for _, name := range []string{"private.pem", "public.pem"} {
		if err := os.WriteFile(filepath.Join("key", "owner", name), []byte("pem of "+name), 0o600); err != nil {
			return err
		}
	}
	return nil
}

// listKeys lists the files of the folder "key" with their content.
func listKeys() string {
	var lines []string
	_ = filepath.WalkDir("key", func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			lines = append(lines, path+"/")
			return nil
		}
		b, _ := os.ReadFile(path)
		lines = append(lines, fmt.Sprintf("%s=%q", path, b))
		return nil
	})
	return strings.Join(lines, "\n")
}
