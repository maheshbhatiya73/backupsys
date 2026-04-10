package cygwin

import "github.com/spf13/cobra"

func NewCygwinCommand() *cobra.Command {
	cygwinCmd := &cobra.Command{
		Use:   "cygwin",
		Short: "Cygwin related commands",
	}

	cygwinCmd.AddCommand(newCheckCommand())
	cygwinCmd.AddCommand(newInstallCommand()) // 👈 ADD THIS

	return cygwinCmd
}