//go:build !unix

package fips

import "errors"

func restart([]string) error {
	return errors.ErrUnsupported
}
