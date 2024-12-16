package cmd

import (
	"bytes"
	"exstream/instruction"
	"testing"
)

func TestPrintCmd(t *testing.T) {
	c := PrintCmd{}

	input := make(chan []byte)
	output := make(chan []byte)
	c.ConnectInput(input)
	c.ConnectOutput(output)

	dataIn := []byte("This is some data stream")

	event := instruction.Event{
		Ctx:  nil,
		Data: [][]byte{dataIn},
	}
	go c.exec(&event)
	go func() {
		input <- dataIn
	}()

	dataOut := <-output

	close(input)
	close(output)
	if bytes.Compare(dataIn, dataOut) != 0 {
		t.Fatalf(`Data mismatch: %s != %s`, dataIn, dataOut)
	}
}

func TestExecCmd(t *testing.T) {
	dataIn := []byte("test\n")
	c := ExecCmd{}

	input := make(chan []byte)
	output := make(chan []byte)
	c.ConnectInput(input)
	c.ConnectOutput(output)

	event := instruction.Event{
		Ctx:  nil,
		Data: [][]byte{[]byte("echo "), dataIn},
	}
	go c.exec(&event)
	dataOut := <-output

	close(input)
	close(output)
	if bytes.Compare(dataIn, dataOut) != 0 {
		t.Fatalf(`Data mismatch: %s != %s`, dataIn, dataOut)
	}
}

func TestExecCmdX(t *testing.T) {
	dataIn := []byte("test\n")
	execCmd := ExecCmd{}

	input := make(chan []byte)
	output := make(chan []byte)

	printCmd := PrintCmd{}
	printCmd.ConnectInput(execCmd.Input)
	printCmd.ConnectOutput(output)

	execCmd.ConnectOutput(printCmd.Output)

	event := instruction.Event{
		Ctx:  nil,
		Data: [][]byte{[]byte("echo "), dataIn},
	}

	go execCmd.exec(&event)
	dataOut := <-output

	close(input)
	close(output)
	if bytes.Compare(dataIn, dataOut) != 0 {
		t.Fatalf(`Data mismatch: %s != %s`, dataIn, dataOut)
	}
}
