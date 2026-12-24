// Command reissue-fixtures writes synthetic public test vectors only.
package main

import (
	"fmt"
	"os"

	"example.com/tessora/internal/verify"
)

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: reissue-fixtures ROOT NEW_DIRECTORY")
		os.Exit(2)
	}
	if err := run(os.Args[1], os.Args[2]); err != nil {
		fmt.Fprintln(os.Stderr, "fixture reissue failed")
		os.Exit(1)
	}
}

func run(root, dir string) error {
	registry, envelopes, err := verify.ReissueFixtures(root)
	if err != nil {
		return err
	}
	if err = os.Mkdir(dir, 0700); err != nil {
		return err
	}
	out, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer out.Close()
	for name, data := range map[string][]byte{"registry.json": registry, "envelopes.json": envelopes} {
		file, err := out.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		_, err = file.Write(data)
		closeErr := file.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
	}
	return nil
}
