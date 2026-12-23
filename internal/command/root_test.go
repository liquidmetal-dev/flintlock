package command_test

import (
	"bytes"
	"testing"

	. "github.com/onsi/gomega"

	"github.com/liquidmetal-dev/flintlock/internal/command"
)

func TestRootCommand_HyphenatedFlagFromEnv(t *testing.T) {
	g := NewWithT(t)

	t.Setenv("FLINTLOCKD_LOG_FORMAT", "json")

	cmd, err := command.NewRootCommand()
	g.Expect(err).NotTo(HaveOccurred())

	cmd.SetArgs([]string{"version"})
	cmd.SetOut(&bytes.Buffer{})
	g.Expect(cmd.Execute()).To(Succeed())

	format, err := cmd.PersistentFlags().GetString("log-format")
	g.Expect(err).NotTo(HaveOccurred())
	g.Expect(format).To(Equal("json"))
}
