# sot: language and architecture

`sot` (Streaming Operator Tasks) runs chains of operators written in `.sot`
files. Items flow through the chain as in a Java stream: initiating operators
produce them, intermediate operators filter and map them, and terminal operators
aggregate them. Shell commands are operators like any other, so existing tools (`curl`,
`jq`, database clients) plug straight into a chain.

```sh
go run ./cmd/sot run examples/01-basics.sot
go run ./cmd/sot run examples/02-shell.sot -def text="a b a"
go run ./cmd/sot check examples/05-curl-json.sot   # validate only
go run ./cmd/sot repl                              # build a chain line by line
go run ./cmd/sot ops                               # list the operators
```

Whatever reaches the end of the chain is printed: strings as they are, other
values as JSON, one item per line.

## Syntax

A document is made of lines. Every line that isn't empty or a comment is an
operator, optionally followed by values.

```
# a comment, at any indentation
range: 1..20
filter: it % 3 == 0
map: it * it
limit: 4
sum
```

- **Operator:** `word: values`, or just `word` when there are no values.
  The lines at the top level form one chain, top to bottom.
- **Indentation:** operators indented below an operator form a sub-chain of
  it. See [Sub-chains and ctx](#sub-chains-and-ctx).

### What an operator takes

Each operator declares how it reads the text after its colon. That keeps
responsibilities apart: data, code and shell lines never mix.

| Input | Operators | The text after the colon is |
|---|---|---|
| Values | `values`, `range`, `read`, `join`, `split`, `limit`, `skip`, `defs` | a list of literal values, split at `;`. Values are never expressions. |
| Raw | `exec` | one piece of text, taken as written (a shell line). Never split. |
| Expression | `map`, `print`, `filter`, `set`, `sort`, `sum`, `groupBy`, ... | one expression, evaluated per item. Never split. |

`sot ops` shows each operator's input. To compute something that an operator
takes as a value, compute it with `map` first. For example, a range up to a
constant:

```
map: 1..ctx.n
flatten
```

### Values

Values come in three forms:

1. **Single line:** after the colon, separated by `;` (only for operators
   that take values). A `;` inside `"double quotes"` doesn't split:
   `values: "a; b"; c` is two values.
2. **Multi-line:** one value per line, starting with `- `. These lines are
   never split.

   ```
   values:
       - a
       - b; still one value
   ```
3. **Block:** a value spanning several lines, between `"""` lines. It can be
   an operator's only value, or one of the `- ` values. The content's common
   indentation is removed; `#` and `-` lines inside are content.

   ```
   exec: """
       for i in 1 2 3; do
           echo "$i"
       done
       """
   ```

Forms 1 and 2 can be combined; the single-line values come first. A
`"double-quoted"` value is a string with Go escapes (`"\n"`), so a separator
can be a space: `join: " "`. In data (`values`, constants, `-def`), numbers,
`true`/`false` and JSON lists or objects are recognized, and anything else is
the text as written.

For operators that take one expression or raw text, forms 2 and 3 are how to
write it on its own line. Several `- ` lines are several expressions, as in
`set` with one binding per line:

```
set: id = it.id
    - name = upper(it.name)
```

### Declarations

Two words declare instead of adding an operator to the chain:

```
defs:
    name="value"
    num=123
    home=$HOME
def: name; param1; param2
    ...body, indented...
```

- `defs` declares constants. Each line indented below it is one `name=value`
  (the `- ` and single-line forms work too). `$NAME` reads the environment
  variable `NAME` when the run starts; an unset variable is an error.
  `sot run -def name=value` overrides a constant, and only declared names can
  be overridden.
- `def` declares a reusable operator. Call it like a builtin, passing each
  param as an expression on its own line:
  `name: param1 = <expr>`, then `- param2 = <expr>`. **Provisional:** this
  syntax was chosen before operator declarations were designed.

## it and ctx

Every step sees two names:

- `it`: the current item's value.
- `ctx`: the context, a map of named values. It holds the document's constants
  (in a def: its params) plus whatever `set` added to the item.

Reading `ctx.name` when there's no `name` in `ctx` is an error, so a typo or
a value from outside the current scope can't go unnoticed. `ctx?.name` reads
an optional value (nil when missing), for example
`ctx?.limit ?? 10`.

Operators such as `map`, `filter` and `sort` take an
[expr-lang](https://expr-lang.org/docs/language-definition) expression, which
uses Go-like syntax. Builtins such as `upper`, `split`, `len`, `filter`, `map`
and `toJSON` are available, plus:

- `str(x)`: the text form of `x`

`map` and `print` both take an expression; they differ in what happens to
the stream:

- `map: "id=" + str(it)` replaces the item's value with the result.
- `print: "id=" + str(it)` writes the result to stdout and passes the item
  on unchanged, value and `ctx`. Without an expression it prints the item.

Only operators that take an expression evaluate one; there are no
placeholders inside values or shell lines. A shell line reads `it` and `ctx`
through environment variables (see [Shell commands](#shell-commands)).

## Sub-chains and ctx

```
range: 1..4
    set: base = it
    map: 1..ctx.base
    flatten
    map: it * it
    sum
map: "sum of squares: " + str(it)
```

Commands indented below a step form its sub-chain:

- **Per item:** the sub-chain runs once for every item the step emits. So
  `sum` above adds up one row at a time: 1, 5, 14, 30.
- **Shared ctx, copied:** the sub-chain sees the item's `ctx`. Anything it
  sets is a copy and stays inside: `ctx.base` doesn't exist after the
  sub-chain.
- **Results continue:** what the sub-chain emits flows on to the next step of
  the outer chain, with the `ctx` the item had before entering.

A chain without indentation behaves the same: every step shares one `ctx` that
`set` extends as items flow down.

## Defs

```
def: times; factor
    map: it * ctx.factor

range: 1..3
times: factor = it + 1
```

A def call passes the caller's item value as `it`. Its `ctx` holds only the
params, each evaluated as an expression in the caller's view. A def can't see
the caller's `ctx`, and nothing it sets comes back out. Defs can call other
defs, but not themselves. A def can't take the name of a builtin.

## Shell commands

`exec` runs once per incoming item; at the start of a chain, it runs once.

- **The line:** everything after the colon, taken as written and run with
  `sh -c`. It is never split, so `;` works as in any shell:
  `exec: for i in 1 2 3; do echo "$i"; done`. Write longer scripts as a
  `"""` block.
- **Input:** the item's value, as text, is the command's stdin.
- **Environment:** `it` and every `ctx` value are environment variables:
  `exec: curl -sf "$base/users/$it" | jq .name`. The shell does the quoting,
  so a value can't change the command line.
- **Output:** stdout becomes the item's new value, with a single trailing
  newline removed. Use `lines`, `split` or `fromjson` to reshape it.
- **Failure:** a non-zero exit stops the run with an error naming the step's
  line.

Commands and relative paths resolve against the `.sot` file's directory.

## Operators

`sot ops` prints the full list with value syntax.

| Kind | Operators |
|---|---|
| Initiating | `range`, `values`, `read`, `exec` |
| Intermediate | `map`, `print`, `set`, `filter`, `fromjson`, `tojson`, `lines`, `split`, `flatten` |
| Intermediate, stateful | `distinct`, `skip`, `sort`, `reverse` |
| Short-circuit | `limit`, `takeWhile`, `first`, `anyMatch`, `allMatch`, `noneMatch` |
| Terminal | `count`, `sum`, `min`, `max`, `collect`, `join`, `groupBy`, `reduce`, `discard` |

Initiating operators run once per incoming item, so one in the middle of a
chain acts like a flat-map: `values: a; b` emits both values for each item.
Terminal operators emit one result item, and steps after them work on that
result (`count`, then `map: it * 2`). Results computed from many items (`count`, `sum`, ...) drop
the values `set` added; the document's constants (in a def: its params) stay in
`ctx`. `first`, `min` and `max` keep the `ctx` of the item they pick.

## Building a chain interactively

`sot repl [file]` builds a document line by line. Each line is checked
against the lines above it, exactly as `sot check` would check the whole
file. A line that makes the document invalid is rejected and not added.
After each accepted line, the chain runs on a sample, and every item is shown
with what the chain put into its ctx:

```
sot> range: 1..3
  = 1
  = 2
  = 3
sot> map: x
  error: line 2: map: "x": unknown name "x": use it or ctx.<name>
sot> set: sq = it * it
  = 1    (ctx: sq=1)
  = 2    (ctx: sq=4)
  = 3    (ctx: sq=9)
sot> map: ctx.nope + 1
  error: line 3: map: "ctx.nope + 1": ctx has no "nope" (ctx: sq)
sot> :undo
  removed: map: ctx.nope + 1
sot> map: it + ctx.sq
  = 2    (ctx: sq=1)
  = 6    (ctx: sq=4)
  = 12    (ctx: sq=9)
```

`map: x` is wrong whatever the data, so it is rejected. Whether ctx holds a
name is known only when the chain runs, so `map: ctx.nope + 1` is kept and
its preview shows the error.

A line inside an open `"""` value is content (the prompt shows `...>`), and a
`def:` waits for its body. Commands start with a colon: `:show`, `:undo`,
`:preview [n]`, `:effects ask|on|off`, `:run`, `:save [file]`,
`:load <file>`, `:clear`, `:ops`, `:help` and `:quit`.

**Tab** completes what the language knows: operator names, def names, the
keywords, def params, and the ctx names known at that point. Those are
constants, the `set` names of the steps above in the same chain and the chains
around it, and inside a def only its params and sets. Values and expressions
are the user's own text, so for those Tab shows a hint instead: the
operator's usage, that `it` is the item and `ctx.<name>` its context, and the
ctx names known there.

**Effects.** A preview never runs an operator with effects (`exec`) without
asking. It asks once per line, and a changed line asks again. A line's results
are cached per input, so the next previews do not repeat the command.
`:effects on` runs them without asking, and `:effects off` never runs them.
`:run` runs the whole document for real, without sample or cache. When input
is piped in (`sot repl < lines.txt`), nothing is asked: previews stop before
such an operator unless `:effects on` is given.

## Architecture

Dependencies point one way, from the CLI down to the core:

```
cmd/sot ──> lang ──> engine ──> spec   (.sot text -> document)
   │                   │   └──> op     (extension contract) ──> stream
   └──> ops ───────────┴──────> eval   (expressions, values, it/ctx) ──> stream
```

| Package | Responsibility | Knows nothing about |
|---|---|---|
| `stream` | `Item`, immutable `Vars`, `Stream`, `Stage`, and the generic operations (`Map`, `Filter`, `FlatMap`, `Limit`, `Aggregate`, `Each`, ...) | Everything else |
| `eval` | Expressions, `it`/`ctx`, scopes, reading literal values | The document syntax, operators |
| `op` | `Def`, `Kind`, `Arg`, `Env`, `Registry` | The document syntax, the builtins |
| `spec` | Parsing `.sot` text into a tree of steps, structural checks | What operators mean, how their text is split |
| `engine` | Compiles a document against a registry, splits each operator's text by its input kind, resolves constants, enforces the scope borders, runs it | Specific operators |
| `ops` | The builtin operators | The document syntax |
| `lang` | Language services for building a document: line-by-line checks, previews with the effects policy and cache, completion and hints | Terminals, editors |
| `cmd/sot` | The command-line interface; `repl` is a readline front end to `lang` | |

**Execution model.** A `Stream` is a function that pushes items to a callback
and stops when the callback returns `false`. That's how short-circuiting works
end to end: `limit: 3` after `exec` means the command runs only 3 times. Every
operator, whatever its kind, is a `Stage` (`Stream` to `Stream`), so stages
compose freely. Streams hold no state between runs, which is what lets
sub-chains and defs run once per item.

**Errors.** Every step is built when the document is loaded. Unknown
operators, wrong value counts, invalid expressions, references to anything
but `it` and `ctx`, missing def params and def cycles all fail before anything
runs, with a line number. Runtime errors name the step that failed.

## Extending in Go

An extension is an `op.Def` registered next to the builtins. Its `Input`
says how the text after its colon is read (`op.Values` is the default). It
receives its values as a list of strings, the same whichever form they were
written in:

```go
reg := ops.Registry()
reg.MustRegister(op.Def{
    Name: "repeat", Kind: op.Intermediate, Usage: "<n>", Doc: "emit each item n times",
    Build: func(arg op.Arg, env op.Env) (stream.Stage, error) {
        el := arg.Elements()
        if len(el) != 1 {
            return nil, fmt.Errorf("expects 1 argument")
        }
        n, err := strconv.Atoi(el[0])
        if err != nil {
            return nil, err
        }
        return stream.FlatMap(func(_ context.Context, it stream.Item) stream.Stream {
            items := make([]stream.Item, n)
            for i := range items {
                items[i] = it
            }
            return stream.Items(items...)
        }), nil
    },
})
prog, err := engine.New(reg, op.Env{}).LoadFile("chain.sot")
```

Set `Effects: true` on an operator that changes or reaches outside the
process (runs commands, writes files, calls the network): previews then ask
before running it.

An operator with `Nested: true` takes the steps indented below it as its own
body, through `arg.Compile()`, instead of the default per-item sub-chain. That
is the hook for control-flow operators such as `parallel` or `switch`.

## Open points

These are not decided yet:

- How operators are declared (`def:` is a placeholder, and close to `defs:`).
  Today a def call takes expressions, one `param = <expr>` per line.
- Whether a sub-chain runs per item (today: `sum` inside it adds up per item)
  or over the whole stream.
- Includes, to share declarations between files.
- Inline comments: only whole-line `#` comments today, because `#` is common in
  shell lines.
