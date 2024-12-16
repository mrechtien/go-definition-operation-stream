package exec

import (
	"bytes"
	"testing"
)

func TestExecCmd(t *testing.T) {
	dataIn := []byte("test\n")
	execCmd := ExecCmd{}

	input := make(chan []byte)
	output := make(chan []byte)

	printCmd := PrintCmd{}
	printCmd.ConnectInput(&execCmd.Cmd)
	printCmd.ConnectOutput(&Cmd{Output: output})

	execCmd.ConnectOutput(&printCmd.Cmd)

	go execCmd.exec([]string{"echo ", string(dataIn)})
	dataOut := <-output

	close(input)
	close(output)
	if bytes.Compare(dataIn, dataOut) != 0 {
		t.Fatalf(`Data mismatch: %s != %s`, dataIn, dataOut)
	}
}
