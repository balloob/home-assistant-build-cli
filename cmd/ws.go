package cmd

import "github.com/spf13/cobra"

var wsCmd = &cobra.Command{
	Use:     "ws",
	Short:   "Send raw Home Assistant WebSocket commands",
	Long:    `Send WebSocket commands that have no dedicated hab command.`,
	GroupID: "other",
}

func init() {
	rootCmd.AddCommand(wsCmd)
}
