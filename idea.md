# Fluent Shell Commands (not the final name I guess)

## This project assembles a basic golang project. 

> The idea behind this project is to create an abstraction layer based on `shell` commands as well as `internal` (buildin) "extensions". Both referred to as `operation` or `operator` regarding a single declaration.
> The goal is to be able to define scripts to solve arbitrary tasks in a descriptive language based on proprietary format in order to execute oprators on a stream of data in a fluent way.
> An analogy could be see in JAV Stream API - with the difference that this projeect implements a differen format describing the processing steps of course.

### That said: this projects features was to handle data in different ways - always sticking to the idea of a "stream of data":

- gathering data: using operators to retrieve from data sources using e.g. curl, any I/O or DB queries
- generating data: iterating over a defined set (e.g. list or map) of data (e.g. numbers, strings, objects, etc.)
- filters: simple types or objects processd as a stream of information can be filtered based on simple predicates or accssing attributes in operators/functions
- mapping: data streams can be mapped to different information, data can be extracted, etc.
- aggregation: combining information for an aggregated result or an agregated data structure representing the final result (that might itself be processed in another step) 

### These types of operations are known:

- Initiating Operation: producing, generating or retrieving data as the basis of the streaming data processing
- Intermediate Operations: operations using and/or changing the stream of data
- Terminal Operations: operations that collect, combine or aggregate elements from the data stream to build the result
- Short-Circuiting Operations: operations that might change the way data is processed, even interrupting it early

The API should allow defining processing steps in a reusable, component oriented way outside the actual processing chain and include other files containing such definitions for reuse and keeping things "DRY".
The most important goal is simplicity: from the start with few knowledge a user should be able to implement simple tasks. Still there should be ways to dive into complexer scenarios - but the latter should be a choice, not an implicit effect.

We must keep clear borders, separating concepts or APIs and contexts, so that no internal decisions or data is "bleeding" though these borders!

### What the user should be able to do

- use external (i.e. shell) and internal (builtin) commands and functions - referred to as operators
- define own operators as building blocks that can be reused outside a processing chain
- write expressions for e.g. filtering, computation or statements in general, based on common golang syntax


## The syntax as the root of an intuitive API

See folder `./examples/` as the playground and starting point for further evolution of this project.

### The event streams moving parts

When writing a function  _the_ item reference named "it" that is one event in the stream and a context named "ctx" this context is controlled by the indentation you previously mentioned. 

So in easy cases you could just define the processing chain on top-level and should be fine, see:

```
exec: for i in {1..5}; do echo "$i"; done
echo: "id=" + it
    curl: "http://somehost/users?" + it
    exec: sed -i s/user://i
write: append=true; separator="\n"; filename=abc.out 
```

Explanation: all _top-level_ steps have their own "ctx" context. Line 3+4 have a child context. Changes to this context are only reflected on the same level or sub-chains, but not the parent (top-level in this case) context.
When line is indented the context will be copied and passed to the sub-chain. 
If a "child" context is changed it will _not_ affect the parent contexts, but copies of the context passed to next leven of a sub-chain.
So the sub-chain concept is less a means to control information flow, but to create isolated contexts _and_ improve readability. It implicitely guides the user to potential building block, that could be extracted and reused (ref: clean code).

### Comment Format

To make tasks easier to read lines starting `#` (hash) can be used for documentation at any level of indentation.

### Using Operators

Every non-empty and non-comment line is considered an operator and represents an external or internal command or data processing function.

### Defining Values

Values are used in different place to define input, pass arguments or assign data. 

3 incarnations exist:

1. single line format: multiple values are separated by `;` semicolon, double quotes are used for string values
2. multi line format: multiple values are defined with each value on its own line prefixed with `- `
3. as an extension to 2. and "one argument only" variant of 1. a value can span multiple lines starting with `"""`, ending with `"""`, while data is only write between those lines not on the prefix/suffix lines itself


### Constant Declarations 

For better readablity and the oportunity to resolve input variables that control and configure data generation, retrieval and processing, constants can be defined as follows:

```
def:
    name="value"
    num=123
    envVar=$ENV_VAR_NAME
```

### Operator Declarations 

```
ops:
    func; args
        

```
