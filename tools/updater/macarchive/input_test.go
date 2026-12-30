//go:build darwin || linux

package macarchive

import "os"

func extractFile(archive, dest string) error {
	data, err := os.ReadFile(archive)
	if err != nil {
		return err
	}
	return Extract(data, dest)
}
