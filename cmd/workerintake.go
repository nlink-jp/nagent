package cmd

import (
	"errors"

	"github.com/nlink-jp/nagent/internal/worker"
	"github.com/spf13/cobra"
)

// runIntakeChild is the evaluation child (design §15.2): its own path,
// never runSession. Until it is built it refuses, so that no evaluation
// spec reaches a session.
func runIntakeChild(_ *cobra.Command, _ worker.Spec, _ string) error {
	return errors.New("the evaluation at intake is not built yet")
}
