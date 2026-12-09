
# What is InStream ... 

<!--
#readme
-->

> `InStream` is a combination of `instruction` and `stream`.

> **Status:** a working implementation lives in this module: `.sot` chains, run with `go run ./cmd/sot run examples/01-basics.sot`, or built in a full-screen editor with `go run ./cmd/sot edit`. See [docs/language.md](docs/language.md) for the language, scoping rules and architecture. The `src/` folder holds the earlier `.ist` prototype.

While `In` references _instruction_, `stream` was initially influenced by the `Java` approach to implement streams for handling data in a fluent API, providing data generation, filtering, mapping and aggregation steps.

- Based on the above the idea of this program is to define every action or decision as a instruction. 
- Every instruction (potentially) consists of input data, parametrization and output data. 
- To support the idea of streaming data processing commands are connected via their input and output.
- Commands can be builtin or executing external programs. Ultimately this should provide flexibility and provide value right from the beginning by integrating existing programs in the processing chain.

# Components of each instruction

- Name: Defines the instruction to execute. Prefixing every step in the processing chain.
- Parameters: Provides configuration to an instruction, that is - depending on the specific instruction - either instantiation or input/output processing time relevant. 
- Context: Passed as part of every event in the input information stream. Contains input data plus additional information. Can be defined and altered at arbitrary steps of the instruction chain (using instructions).
- Kind: Linked to the implementation mapped by the name of the instruction.

# Kinds of instructions

The generic approach this program is taking requires to define some boxes we put our items into.

## Contributor

> Provides data to the stream
- 
- **with:** ;1;2;3;22;123;99
- **range:** 1..22
- **from:** /tmp/read-this
- **from:** /tmp/read-this | lines
- **from:** /tmp/read-this | split-lines:;

## External

> Executes an external programm - parameter line/block will be executed after evaluation placeholders against current context.

- **exec:** curl -X get http://host:port/path<ctx.id>
- **exec:** [[parameter line]]


## Condition & Filter

> Applies conditions on stream events

- **switch:** 
- **filter:** 
- **:** 

## Mapper

> Transforms data and/or maps it 

- **:** 

## Logger & Printer

- **:** 

## Aggregator

TODO

- **:**


# Ideas - just dreaming here



# finding the right name...

### terms
- instruction, instruction, execution, program, processing
- arguments, parameters, configuration
- input & output
- flow, stream, chain
- step, stage,


### fart storming

instream
exstream
prostream

### NOT ideas

- io processing
-

....
