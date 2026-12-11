# DefOpS: definition operation streams

DefOpS runs small data pipelines written in a light, line-based format: the
`.dos` file. Each line is an operation. Items flow through the lines from top
to bottom, so producing, filtering, transforming and collecting data, calling
shell commands and HTTP APIs read like a list of steps:

```
range: 1..20
filter: it % 3 == 0
map: it * it
limit: 4
sum
```

That prints `270`: the squares of 3, 6, 9 and 12, added up.

> **No, that's not a typo.** It's Def**Op**S, not DevOps, and `.dos` files
> won't boot your old PC. The name is literal: **def**initions and
> **op**erations, written in a fluent description language, run over a
> **s**tream of events.

> **Status:** a working implementation in Go: the `defops` command line tool
> with a full-screen editor, the language described in
> [docs/language.md](docs/language.md), and examples in
> [examples/](examples/). The language is still evolving.

## Quick start

DefOpS needs Go 1.26 or later.

```
make build                         # builds bin/defops
bin/defops run examples/01-basics.dos
bin/defops edit                       # write a chain with completion and live previews
```

| Command | Does |
|---|---|
| `defops run <file> [name=value ...] [-- args ...]` | run the file's chain; `name=value` overrides a constant, and the args after `--` go to the constant declared as `$@`. Prompts take their defaults |
| `defops cli <file> [name=value ...] [-- args ...]` | run it, and ask the prompts on the terminal |
| `defops check <file>` | check the file without running anything |
| `defops edit [file] [name=value ...]` | edit in a full-screen editor, with completion and a live preview; `name=value` are values for previews, never saved |
| `defops ops` | list the builtin operations and what they take |
| `defops help` | show the usage |

`run`, `cli` and `check` take `-v` to log each phase of loading and running
to stderr, and `-debug` to also log every item each step emits
([Logging](docs/language.md#logging)).


## A stream at a glance

A chain reads from top to bottom, the way its items flow. Most chains have
this shape:

```
 produce / retrieve   range, values, read, exec, http         items enter the stream
         │
         ▼
 change / select      map, select, set, flatten, fromJSON     transform or pick data, per item
         │
         ▼
 enrich               sidechain, with exec, http, ... below   add a named value next to it
         │
         ▼
 side effects         write; peek, with exec, http below it   act on the world; the item
         │                                                     passes on unchanged
         ▼
 filter               filter, distinct, skip, limit           drop the items not wanted
         │
         ▼
 aggregate            sum, count, collect, join, groupBy      one result at the end
```

The middle stages are all intermediate steps: they can repeat and come in
any order. The same shape as a chain:

```
range: 1..10
map: it * it
peek: exec: echo "$it" >> squares.log
filter: it % 2 == 0
sum
```

It prints `220`, the sum of the even squares. Since `peek` comes before
`filter`, `squares.log` gets all ten squares.

## The basics

- **Operations.** Every line that isn't empty or a `# comment` is an
  operation: `name: value`, or just `name`. An operation produces items
  (`range`, `values`, `read`, `exec`, `http`), works on each item (`map`,
  `filter`, `select`, `print`), asks the user (`prompt`), runs steps for
  their side effects (`peek`), stops early (`limit`, `first`) or ends the
  chain with one result (`sum`, `count`, `collect`, `join`). `defops ops`
  lists them all.
- **Items.** What flows through the chain. In an expression, `it` is the
  current item. It is read-only: `map` is how an item changes.
- **Values.** What follows the colon depends on the operation. Some take
  literal data (`values: "a"; "b"`), some an expression (`map: it * 2`),
  and `exec` takes a shell line as written. Expressions use
  [expr-lang](https://expr-lang.org/docs/language-definition) syntax, and a
  `"string"` in one can hold `{{ expression }}` templates.
- **Params.** An operation with more than one setting takes them by name,
  `name = value`, separated by `;` or one per `- ` line:
  `http: url = def.api + "/users"; timeout = "5s"`.
- **ctx.** A context of named values that the steps of a chain share.
  `set: ctx.total = 0` writes a value, and `ctx.total` reads it.
- **Sub-chains.** Lines indented below an operation run per item, with a
  copy of `ctx`: what they change stays inside.

## The three sections: inc:, def: and ops:

Besides the chain, a file has up to three sections. Each appears once, its
keyword alone on a line, with one declaration per indented line below it.

| Section | Declares | Used as |
|---|---|---|
| `inc:` | other `.dos` files to include, one `- path` per line | their constants and operations become this file's |
| `def:` | constants, `name=value` | `def.<name>`, read-only, everywhere |
| `ops:` | operations of your own: `name: param1; param2 = default`, with their steps indented below | `ops.<name>: param1 = value`, like a builtin |

How they connect, in [examples/12-overview.dos](examples/12-overview.dos):

```
# other files: their constants and operations become this file's
inc:
    - lib/text.dos

# constants, read everywhere as def.<name>
def:
    greeting="hello"

# operations of your own, called as ops.<name>
ops:
    # a greeting for the item; mark has a default
    greet: mark = "."
        map: "{{def.greeting}}, {{it}}{{mark}}"

# the chain: one operation per line, the items flow from top to bottom
values: "ada"; "linus"
ops.greet: mark = "!"
ops.wrap: prefix = "<"; suffix = ">"
collect
map: join(it, def.separator)
```

```
$ defops run examples/12-overview.dos
<hello, ada!>, <hello, linus!>
$ defops run examples/12-overview.dos greeting=hi
<hi, ada!>, <hi, linus!>
```

- **`inc:`** brings in [examples/lib/text.dos](examples/lib/text.dos). The
  chain gets its operation `wrap` and its constant `separator`. An included
  file's own chain does not run.
- **`def:`** declares `greeting`. Every step reads it as `def.greeting`, the
  body of `greet` included, and `greeting=hi` overrides it for a run.
  A constant's value can be a literal, an expression of the constants above
  it, or an operation line, such as `token=exec: cat token.txt`.
- **`ops:`** declares `greet` with one param, `mark`, whose default is `"."`.
  The chain calls it as `ops.greet: mark = "!"`. In its body, the item
  arrives as `it` and the params are read by name, `mark`, read-only. The
  body's `ctx` starts empty: nothing leaks in from the caller or back out.
- **The chain** connects them: a builtin operation (`values`), your own
  (`ops.greet`), an included one (`ops.wrap`), and constants from this file
  and the included one (`def.greeting`, `def.separator`).

The prefixes tell where each name comes from: `def.` a constant, `ops.` a
declared operation, `ctx.` the context, and a bare name in a body a param.
A constant, operation or param that isn't declared is an error before
anything runs.

## How data flows

Five kinds of data are in play while a chain runs:

| | Is | Lives | Is seen by | Changes by |
|---|---|---|---|---|
| `it` | the current item | from one step to the next | the step working on it | `map`, which hands a new item on |
| a sidechain's name | a value bound to the item, next to `it` | with the item, from the sidechain to the end of its level | the steps after the sidechain, and the chains below them | nothing; the next aggregation ends it |
| `ctx.<name>` | named values of a chain level | one `ctx` per chain level and run | every step of that level | `set` |
| `def.<name>` | a constant | worked out once, when a run starts | every step, in every file | nothing; `name=value` after the file overrides it for a run |
| a param | a setting of a declared operation | one call, for one item | the operation's body only | nothing: it is read-only |

- **Down the chain:** each step takes the items of the step above and hands
  items on: one per item (`map`), fewer (`filter`, `limit`), more
  (`flatten`, `select`), or one at the end (`sum`, `collect`).
- **Across items:** the steps of a chain share its `ctx`, so a value set
  for one item is there for the next ones: `ctx` counts and collects.
- **Into a sub-chain:** the lines indented below a step run for each item
  it hands on, with a copy of `ctx`. Their items continue in the outer
  chain; what they `set` stays inside.
- **Into a declared operation:** `ops.<name>: param = value` works out each
  param in the caller's view, seeing the caller's `it`, `ctx` and
  constants. The body gets the item as `it`, the params by name and an
  empty `ctx`. Its items continue in the caller's chain, and its `ctx`
  stays behind.
- **Through a shell line:** `exec` gets the item as stdin and the names as
  environment variables (see below). Its output becomes the next item.
- **Aside, with peek:** the lines indented below `peek` run per item like a
  sub-chain, but what they emit is dropped: the item itself passes on
  unchanged, so `exec` or `http` there only act. One step can go on its
  line: `peek: exec: echo "$it" >> seen.log`.
- **Choosing, with switch:** `case: <expr>` lines below `switch`, each
  with its steps below it, and a `default` last. An item runs through the
  steps of the first case it meets; with no case for it, it passes on
  unchanged.
- **Aside, with sidechain:** `sidechain: size` runs the lines indented
  below it per item too, and keeps what they emit under the name `size`,
  next to `it`. Inside, what flows is `size`, and `it` stays the item. If
  they emit several values for an item, the item goes on once for each.

```
values: {"name": "web", "dir": "/srv/web"}
sidechain: size
    exec: du -sk "$it_dir" | cut -f1
    map: int(size)
map: "{{it.name}}: {{size}} KB"
```

```
set: ctx.total = 0
values: 1; 2; 3
set: ctx.total += it
    # a sub-chain: works on a copy of ctx
    set: ctx.total = 100
map: "{{it}}: total so far {{ctx.total}}"
```

```
1: total so far 1
2: total so far 3
3: total so far 6
```

The chain's `ctx` keeps the running total from item to item. The sub-chain
sets `100` in its own copy, so the outer chain never sees it.

## Names at a glance

A shell line (`exec`) reads the same names as environment variables, with
`_` for the `.`:

| | In an expression | In a shell line |
|---|---|---|
| the item | `it` | `$it` |
| a field of a map item | `it.name` | `$it_name` |
| a ctx value | `ctx.name` | `$ctx_name` |
| a constant | `def.name` | `$def_name` |
| a param, in a declared operation | `name` | `$name` |
| a sidechain's name | `size` | `$size` |

```
exec: curl -sf "$def_api/users/$it" | jq .name
```

## Learn more

- [docs/language.md](docs/language.md): the whole language: values,
  params, templates, `ctx` and sub-chains, HTTP, structured data and
  selectors, parallel lanes and branches, and the architecture.
- [docs/operations.md](docs/operations.md): every operation, what it takes
  and its params, generated from their definitions (`make docs`).
- [docs/editor.md](docs/editor.md): the full-screen editor, `defops edit`.
- [examples/](examples/): runnable files, from the basics to shell commands,
  declared operations, collections, JSON and YAML, repetition, parallel
  lanes, includes, HTTP and data piped in on stdin. `make examples` runs the
  ones that work offline.
- [examples/sketches/](examples/sketches/): earlier ideas, rewritten in
  today's syntax. They are checked but not run, since their hosts are made
  up.
