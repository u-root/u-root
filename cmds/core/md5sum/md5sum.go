// Copyright 2018 the u-root Authors. All rights reserved
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// md5sum prints an md5 hash generated from file contents.
package main

import (
	"crypto/md5"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
)

func calculateMd5Sum(r io.Reader) ([]byte, error) {
	md5Generator := md5.New()
	if _, err := io.Copy(md5Generator, r); err != nil {
		return nil, err
	}
	return md5Generator.Sum(nil), nil
}

func md5Sum(r io.Reader, w io.Writer, args ...string) error {
	if len(args) == 0 {
		h, err := calculateMd5Sum(r)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(w, "%x\n", h)
		if err != nil {
			return err
		}

		return nil
	}

	var errs error
	for _, arg := range args {
		fileDesc, err := os.Open(arg)
		if err != nil {
			errs = errors.Join(errs, err)
			continue
		}

		defer fileDesc.Close()
		h, err := calculateMd5Sum(fileDesc)
		if err != nil {
			errs = errors.Join(errs, err)
			continue
		}

		_, err = fmt.Fprintf(w, "%x %s\n", h, args[0])
		if err != nil {
			errs = errors.Join(errs, err)
		}
	}

	return errs
}

func main() {
	flag.Parse()
	if err := md5Sum(os.Stdin, os.Stdout, flag.Args()...); err != nil {
		log.Fatal(err)
	}
}
