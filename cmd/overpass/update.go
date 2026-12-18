package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/ebuckley/overpass-go/internal/overturenz"
	"github.com/ebuckley/overpass-go/store/boltstore"
)

func updateNZ(input dataInput, target string, verbose bool, options boltstore.WriterOptions) error {
	release, err := overturenz.Release(input.overtureRelease)
	if err != nil {
		return err
	}
	input.format = "overture"
	input.overtureRelease = release
	current, err := alreadyIndexed(input, target)
	if err != nil {
		return err
	}
	if current {
		if verbose {
			fmt.Fprintln(os.Stderr, "Already indexed Overture", release)
		}
		return nil
	}

	keep := input.path != "-"
	if !keep {
		input.path = target + ".overture"
	}
	input.path = filepath.Join(input.path, release)
	fmt.Fprintln(os.Stderr, "Importing Overture", release)
	if err := overturenz.Download(input.path, release); err != nil {
		return err
	}
	if err := indexData(input, target, "", verbose, options); err != nil {
		return err
	}
	if !keep {
		overturenz.Clean(input.path)
	}
	return nil
}

func alreadyIndexed(input dataInput, target string) (bool, error) {
	var routes os.FileInfo
	if input.busRoutesFrom != "" {
		var err error
		routes, err = os.Stat(input.busRoutesFrom)
		if err != nil {
			return false, err
		}
	}
	current, err := os.Stat(target)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if routes != nil {
		if os.SameFile(routes, current) {
			return false, fmt.Errorf("bus route source must differ from target")
		}
		if routes.ModTime().After(current.ModTime()) {
			return false, nil
		}
	}
	db, err := boltstore.Open(target)
	if err != nil {
		return false, err
	}
	defer db.Close()
	return db.Attribution() == input.attribution(), nil
}
