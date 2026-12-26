package cli

import (
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
)

// Every command has help, and no two commands answer to one name.
func TestCommandTree(t *testing.T) {
	var walk func(c *cobra.Command)
	walk = func(c *cobra.Command) {
		seen := map[string]bool{}
		for _, sub := range c.Commands() {
			assert.NotEmpty(t, sub.Short, "%s has no help", sub.CommandPath())
			assert.False(t, seen[sub.Name()], "two commands called %q", sub.CommandPath())
			seen[sub.Name()] = true
			walk(sub)
		}
	}
	app := &App{Getenv: func(string) string { return "" }}
	walk(app.root())
}
