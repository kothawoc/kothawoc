package main

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"strings"

	"personalsync/profile"
	"personalsync/vault"
)

// startOver sets aside a profile that could not be opened because of err.
func startOver(place profile.Place, err error) error {
	switch {
	case err == nil:
		return errors.New("this profile can be opened, so there is no need to start over")
	case !errors.Is(err, vault.ErrLocked) && !errors.Is(err, vault.ErrCode):
		return err
	}
	fmt.Print(`This device becomes a new one, which you have to pair with your others again.
Remove the old one there. Nothing is deleted: files that are not encrypted stay,
and what cannot be opened is moved to a folder of its own.
Type "yes" to go on: `)
	line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	if strings.TrimSpace(line) != "yes" {
		return errors.New("nothing was changed")
	}
	aside, err := profile.StartOver(place)
	if err != nil {
		return err
	}
	fmt.Println("What could not be opened is in", aside)
	return nil
}
