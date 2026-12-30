// Copyright 2026 Aerospike
// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"errors"
	"os"

	asConf "github.com/aerospike/aerospike-management-lib/asconfig"
	"github.com/spf13/cobra"

	"github.com/aerospike/asconfig/conf"
	"github.com/aerospike/asconfig/edit"
	"github.com/aerospike/asconfig/param"
)

var errNoSettings = errors.New("missing required flag '--set'")

func newUpdateCmd() *cobra.Command {
	res := &cobra.Command{
		Use:   "update [flags] --set <path>=<value> [--set ...] <path/to/config_file>",
		Short: "Set parameters in an Aerospike configuration file.",
		Long: `Update sets parameters in a yaml or conf Aerospike configuration file. Its comments and order stay as they are.

A parameter that is in the file gets the new value, and one that isn't is added to its section.
A path has the names of sections in braces, as in the output of 'asconfig diff files'. The name of a
parameter is enough if there is only one place for it. 'asconfig list parameters' shows where a parameter belongs.

The result is validated for the version passed to the --aerospike-version option, unless version metadata
is present in the file or the --force option is used. If a parameter can't be set, or the result
isn't valid, nothing is written.
If a file path is not provided, update reads from stdin.`,
		Example: `  asconfig update -a 8.2.1 --set sindex-builder-threads=5 aerospike.conf --output new.conf
  asconfig update -a 8.2.1 --set 'namespaces.{test}.replication-factor=2' \
    --set 'namespaces.{test}.storage-engine.flush-size=1M' aerospike.conf --output aerospike.conf`,
		RunE: runUpdateCommand,
	}

	res.Flags().AddFlagSet(getCommonFlags())
	res.Flags().StringArray("set", nil, "A parameter and its new value, as <path>=<value>. Can be repeated.")
	res.Flags().BoolP("force", "f", false, "Override checks for supported server version and config validation")
	res.Flags().StringP("output", "o", os.Stdout.Name(), "File path to write output to")
	res.Flags().
		StringP("format", "F", "conf", "The format of the source file(s). Valid options are: yaml, yml, and conf.")

	res.Version = VERSION

	return res
}

func runUpdateCommand(cmd *cobra.Command, args []string) error {
	logger.Debug("Running update command")

	if len(args) > 1 {
		return errTooManyArguments
	}

	settings, err := cmd.Flags().GetStringArray("set")
	if err != nil {
		return err
	}

	if len(settings) == 0 {
		return errNoSettings
	}

	force, err := cmd.Flags().GetBool("force")
	if err != nil {
		return err
	}

	srcPath := os.Stdin.Name()
	if len(args) > 0 {
		srcPath = args[0]
	}

	format, err := getConfFileFormat(srcPath, cmd)
	if err != nil {
		return err
	}

	src, err := os.ReadFile(srcPath)
	if err != nil {
		return err
	}

	schemas, err := param.NewSchemas()
	if err != nil {
		return err
	}

	version, err := updateVersion(cmd, src, schemas, force)
	if err != nil {
		return err
	}

	catalog, err := getCatalog(schemas, version)
	if err != nil {
		return err
	}

	out, err := edit.NewEditor(schemas, catalog, mgmtLibLogger).Set(src, format, settings)
	if err != nil {
		return err
	}

	if !force {
		if err = validateUpdated(cmd, out, format, version); err != nil {
			return err
		}
	}

	outputPath, err := cmd.Flags().GetString("output")
	if err != nil {
		return err
	}

	outputPath, err = determineOutputPath(outputPath, srcPath, format)
	if err != nil {
		return err
	}

	logger.Debugf("Writing updated data to: %s", outputPath)

	return writeUpdated(outputPath, out)
}

func writeUpdated(path string, data []byte) error {
	if path == os.Stdout.Name() {
		_, err := os.Stdout.Write(data)
		return err
	}

	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, outputFilePermissions)
	if err != nil {
		return err
	}

	_, err = file.Write(data)

	return errors.Join(err, file.Close())
}

// updateVersion returns the server version to use: that of --aerospike-version, or of
// the file's metadata. With --force, neither is needed, and the newest one is used.
func updateVersion(cmd *cobra.Command, src []byte, schemas *param.Schemas, force bool) (string, error) {
	version, err := cmd.Flags().GetString("aerospike-version")
	if err != nil {
		return "", err
	}

	inFile, err := getMetaDataItemOptional(src, metaKeyAerospikeVersion)
	if err != nil {
		return "", errors.Join(errMissingAerospikeVersion, err)
	}

	switch {
	case version != "" && inFile != "" && version != inFile:
		logger.Warnf("The file's metadata has Aerospike version %s, and stays as it is", inFile)
		return version, nil
	case version != "":
		return version, nil
	case inFile != "":
		return inFile, nil
	case force:
		return schemas.Newest(), nil
	default:
		return "", errMissingAerospikeVersion
	}
}

func validateUpdated(cmd *cobra.Command, src []byte, format asConf.Format, version string) error {
	cfg, err := asConf.NewASConfigFromBytes(mgmtLibLogger, src, format)
	if err != nil {
		return err
	}

	verrs, err := conf.NewConfigValidator(cfg, mgmtLibLogger, version).WithFormat(format).Validate()
	if verrs != nil && len(verrs.Errors) > 0 {
		cmd.Print(verrs.Error())
		return errors.Join(conf.ErrConfigValidation, ErrSilent)
	}

	return err
}
