package main

import (
	"flag"
	"github.com/posener/complete/v2"
	"github.com/posener/complete/v2/predict"
)

var (
	// Add variables to the program.
	name      = flag.String("name", "", "")
	something = flag.String("something", "", "")
	nothing   = flag.String("nothing", "", "")
)

func main() {
	// Create the complete command.
	// Here we define completion values for each flag.
	cmd := &complete.Command{
		Flags: map[string]complete.Predictor{
			"name":      predict.Set{"foo", "bar", "foo bar"},
			"something": predict.Something,
			"nothing":   predict.Nothing,
		},
	}
	// Run the completion - provide it with the binary name.
	cmd.Complete("my-program")
	// Parse the flags.
	flag.Parse()
	// Program logic...
}
