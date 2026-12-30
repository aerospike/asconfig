// Copyright 2026 Aerospike
// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"errors"
	"fmt"
	"os"

	asConf "github.com/aerospike/aerospike-management-lib/asconfig"
	"github.com/spf13/cobra"

	"github.com/aerospike/asconfig/param"
	"github.com/aerospike/asconfig/upgrade"
)

var (
	errNoVersionTo        = errors.New("missing required flag '--to'")
	errNoVersionFrom      = errors.New("missing required flag '--from', since the file doesn't have the server version")
	errUpgradeNeedsChange = errors.New("the file needs changes for the upgrade")
)

func newUpgradeCmd() *cobra.Command {
	res := &cobra.Command{
		Use:   "upgrade [flags] --to <version> <path/to/config_file>",
		Short: "Report what a configuration file needs for a newer Aerospike server version.",
		Long: `Upgrade reports what to do about an Aerospike configuration file before an upgrade of the server. It changes nothing.

The report has the parameters that aren't valid for the newer version, and what to use instead. Then it has
what works in another way without an error, such as a default that changed, what is deprecated, and what to do
before the upgrade that isn't in the file.

The current version is that of the --from option, or of the metadata in the file, which 'asconfig generate' writes.
If a file path is not provided, upgrade reads from stdin.

The exit code is 0 if the file is valid for the newer version, and 1 if it has to change.`,
		Example: `  asconfig upgrade --from 6.4.0 --to 8.1.2 aerospike.conf
  asconfig generate -h 10.0.0.1 | asconfig upgrade --to 8.1.2`,
		RunE: runUpgradeCommand,
	}

	res.Flags().String("from", "", "The current Aerospike server version. Ex: 6.4.0 or 6.4.0.34.\n"+
		"The default is the version in the file's metadata.")
	res.Flags().String("to", "", "The Aerospike server version to upgrade to. Ex: 8.1.2.")
	res.Flags().
		StringP("format", "F", "conf", "The format of the source file(s). Valid options are: yaml, yml, and conf.")

	res.Version = VERSION

	return res
}

func runUpgradeCommand(cmd *cobra.Command, args []string) error {
	logger.Debug("Running upgrade command")

	if len(args) > 1 {
		return errTooManyArguments
	}

	srcPath := os.Stdin.Name()
	if len(args) > 0 {
		srcPath = args[0]
	}

	format, err := getConfFileFormat(srcPath, cmd)
	if err != nil {
		return err
	}

	to, err := cmd.Flags().GetString("to")
	if err != nil {
		return err
	}

	if to == "" {
		return errNoVersionTo
	}

	src, err := os.ReadFile(srcPath)
	if err != nil {
		return err
	}

	from, err := upgradeFrom(cmd, src)
	if err != nil {
		return err
	}

	schemas, err := param.NewSchemas()
	if err != nil {
		return err
	}

	for _, version := range []string{from, to} {
		if _, err = getCatalog(schemas, version); err != nil {
			return err
		}
	}

	cfg, err := asConf.NewASConfigFromBytes(mgmtLibLogger, src, format)
	if err != nil {
		return err
	}

	report, err := upgrade.NewReport(mgmtLibLogger, schemas, cfg, format, from, to)
	if err != nil {
		return err
	}

	fmt.Fprint(cmd.OutOrStdout(), report.String())

	if !report.Clean() {
		return errors.Join(errUpgradeNeedsChange, ErrSilent)
	}

	return nil
}

// upgradeFrom returns the current server version: that of --from, or of the file's
// metadata.
func upgradeFrom(cmd *cobra.Command, src []byte) (string, error) {
	from, err := cmd.Flags().GetString("from")
	if err != nil {
		return "", err
	}

	inFile, err := getMetaDataItemOptional(src, metaKeyAerospikeVersion)
	if err != nil {
		return "", errors.Join(errMissingAerospikeVersion, err)
	}

	switch {
	case from != "":
		return from, nil
	case inFile != "":
		logger.Infof("The current version is %s, from the file", inFile)
		return inFile, nil
	default:
		return "", errNoVersionFrom
	}
}
