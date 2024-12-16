package main

type Iface interface {
	Ping()
}

type Parent struct {
	Val string
}

func (p *Parent) Ping() {
	print("\nParent\n")
}

type ChildA struct {
	*Parent
}

func (c *ChildA) PingX() {
	print("\nChildA\n")
}

func mainXXX() {
	var p Iface

	p = &ChildA{}

	p.Ping()

}
