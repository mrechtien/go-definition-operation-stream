# DefOpS: language and architecture

DefOpS (definition operation streams) runs chains of operations written in
`.dos` files, with the `defops` command. Items flow through the chain as in a Java stream: initiating operations
produce them, intermediate operations filter and map them, and aggregate
operations fold them into one result. Shell commands are operations like any other, so existing tools (`curl`,
`jq`, database clients) plug straight into a chain.

```sh
go run ./cmd/defops run examples/01-basics.dos
go run ./cmd/defops run examples/02-shell.dos -def text="a b a"
go run ./cmd/defops cli examples/sketches/cleanup-previews.dos   # run, and ask the prompts on the terminal
go run ./cmd/defops check examples/05-curl-json.dos   # validate only
go run ./cmd/defops edit                              # build a chain in a full-screen editor
go run ./cmd/defops ops                               # list the operations
```

Whatever reaches the end of the chain is printed: strings as they are, other
values as JSON, one item per line.

## Syntax

A document is made of lines. Every line that isn't empty or a comment is an
operation, optionally followed by values.

```
# a comment, at any indentation
range: 1..20
filter: it % 3 == 0
map: it * it
limit: 4
sum
```

- **Operation:** `word: values`, or just `word` when there are no values.
  The lines at the top level form one chain, top to bottom. An operation may
  work like an operator (`filter`, `map`) or a command
  (`exec`, `http`); `defops ops` lists them all.
- **Indentation:** operations indented below an operation form a sub-chain of
  it. See [Sub-chains and ctx](#sub-chains-and-ctx).

### What an operation takes

Each operation declares how it reads the text after its colon. That keeps
responsibilities apart: data, code and shell lines never mix.

| Input | Operations | The text after the colon is |
|---|---|---|
| Values | `values`, `range`, `join`, `split`, `limit`, `skip`, `last`, `pause` | a list of literal values or constants (`def.<name>`), split at `;`. Values are never expressions. |
| Raw | `exec` | one piece of text, taken as written (a shell line). Never split. |
| Expression | `map`, `print`, `filter`, `set`, `sort`, `sum`, `groupBy`, ... | one expression, evaluated per item. Never split. |
| Named | `http`, `read`, `parallel`, `fanout`, `repeatIf`, calls of declared operations (`ops.<name>`) | params, `name = <value>`, split at `;` or one per `- ` line. See [Params](#params). |

`defops ops` shows each operation's input. A value may be a constant,
`def.<name>`, which is known when a run starts: `range: 1..def.n`,
`limit: def.max`, `join: def.separator`. To compute something else that an
operation takes as a value, compute it with `map` first. For example, a
range up to a ctx value:

```
map: 1..ctx.n
flatten
```

### Values

Values come in three forms:

1. **Single line:** after the colon, separated by `;` (only for operations
   that take values). A `;` inside `"double quotes"` doesn't split:
   `values: "a; b"; "c"` is two values.
2. **Multi-line:** one value per line, starting with `- `. These lines are
   never split.

   ```
   values:
       - "a"
       - "b; still one value"
   ```
3. **Block:** a value spanning several lines, between `'''` lines. It can be
   an operation's only value, or one of the `- ` values. The content's common
   indentation is removed; `#` and `-` lines inside are content, and so are
   double quotes, so JSON can be written as it is. In data (`values`), a
   block is a string, the text as written.

   ```
   exec: '''
       for i in 1 2 3; do
           echo "$i"
       done
       '''
   ```

**Lists and maps over several lines.** A line that ends with a `[` or `{`
it leaves open goes on over the lines below, up to the one that closes it.
This works wherever a list or map is written: after an operation's colon,
on a `- ` line, as a param's value and as a constant. Indentation inside is
free; `#` lines and blank lines inside are left out. A comma before the
closing `]` or `}` is fine, also in JSON data. Text after the closing
bracket still belongs to the value (`}; other = 1`).

```
def:
    hosts=[
        "web-1",
        # "web-2",
        "web-3",
    ]
prompt:
    - ask = "Remove it?"
    - into = "remove"
    - options = {
          "y": "yes",
          "n": "no",
      }
    - default = "n"
```

Only a `[` or `{` at the end of a line opens one: `map: [1,` alone is an
unclosed list, an error. Strings don't go on over lines; a long text goes
into a `'''` block.

Forms 1 and 2 can be combined; the single-line values come first. Only
operations that take several values have `- ` lines: `values`, `read`, `set`,
`fromJSON`, `fromYAML`, `select`, the operations that take
params (`http`, `read`, `parallel`, `fanout`, `repeatIf`) and calls of declared
operations with params. `def:` and `ops:` are sections, not operations: they stand alone on
their line, with each declaration on its own line below them. An operation that takes one value (`map`, `filter`, `exec`, `limit`,
...) takes it after the colon, or as a block opened there (`exec: '''`); one
that takes none (`count`, `flatten`, ...) has nothing after its colon.

**Literals.** Wherever data is written (`values`, the separator of `join`
and `split`, constants, the defaults of `${NAME:<default>}`), a value is a
literal, one of:

| Literal | Is |
|---|---|
| `"text"` | a string, always in double quotes, with Go escapes (`"\n"`); so a separator can be a space: `join: " "` |
| `12`, `-1.5`, `2e3` | a number: `.` before the decimals, no `,` between digits |
| `true`, `false` | a boolean |
| `[1, "a"]`, `{"k": 1}` | a JSON list or object |

Anything else is an error that says so: `values: a` is refused, write
`values: "a"`. Only a `'''` block is text as it is written.

**Reading files.** `read` takes params (see [Params](#params)):

```
# the whole file as one string
read: path = "data.txt"
# one item per line (\n or \r\n)
read: path = "data.txt"; lines = true
# one item per part; a final "," adds no empty part
read: path = "data.txt"; separator = ","
# the path may be computed
read: path = "{{def.dir}}/data.txt"
# path defaults to it: the path comes from each item
values: "a.txt"; "b.txt"
read: lines = true
```

Split this way, a file is read part by part, so `limit` stops reading early.

**Writing files.** `write` is `read`'s counterpart, with the same params.
It writes each item's value as text (lists and maps as JSON; `toYAML`
before it for YAML), and the item passes on unchanged:

```
# each item is a file of its own: the path is worked out per item
write: path = "{{it.name}}.json"
# one line per item, each ending with \n
write: path = "names.txt"; lines = true
# one part per item, separated by ", ", none at the end
write: path = "names.csv"; separator = ", "
```

- **A run starts a file afresh:** with `lines` or `separator`, the first
  item a run writes to a path replaces the file, the others are added after
  it. That holds across steps and inside `peek` too, so `read` with the same
  params reads the items back. Without them, each item replaces the file.
- **The path** is relative to the document's folder, like `read`'s; its
  folder must exist. `path` has no default: the item is what is written.
- **Effects:** `write` acts on the world, so previews ask before running it.
- To write something other than the item and go on with the item, put
  `write` in a `peek` with a `map` before it.

An operation that takes one expression or raw text takes it after the colon;
a long one goes into a block opened there (`filter: '''`). `set` takes several
expressions, one binding per `- ` line:

```
set: ctx.id = it.id
    - ctx.name = upper(it.name)
```

### Params

An operation with more than one setting takes them by name: `http`, `read`,
`parallel`, `fanout`, `repeatIf`, and every call of a declared operation. Each param is `name = <value>`, after the colon
separated by `;`, or one per `- ` line; there are no positional values.

```
http: url = def.api + "/todos"; query = {userId: 1}
    - headers = merge(def.headers, {authorization: "Bearer {{def.token}}"})
    - timeout = "5s"
```

A value is one of:

- **a literal:** `"text"`, `12`, `true`, `{a: 1}`, `[1, 2]` (JSON too);
- **an operation line:** it starts with `word:` or `ops.<name>`, such as
  `read: path = "body.json"`. It runs for
  the item the operation works on, which it sees as `it`, with a copy of the
  caller's `ctx`. Its one item is the value, several are a list, none is an
  error. A
  command there has effects like any other: previews ask first.
- **an expression,** evaluated per item, which sees `it`, `ctx` and `def`,
  and in the body of a declared operation its params.

A `;` starts a new param only when `name =` follows it, so an operation line
keeps its own `;`: in `body = exec: date; uptime`, `exec` runs both
commands.

Params without a default are required; a missing one is an error, found
before anything runs (the editor accepts the line, as the param may still
come on a `- ` line below, and shows the problem until it does). An
operation's params have types: a literal of the wrong type is refused when
the document is checked, any other value when it is worked out, with the
param's name in the message. `defops ops` lists the params of each operation,
and the editor completes their names and choices (such as `method`).

**Templates.** In an expression, a `"double-quoted"` string may hold
`{{ <expression> }}` parts, each replaced by its value as text (lists and
maps as JSON): `"Bearer {{def.token}}"`, `"{{def.api}}/users/{{it.id}}"`.
This works wherever expressions are: params, `map`, `print`, constants, ...;
not in data (`values:`) or shell lines, which have their own `$name`. `\{`
is a literal `{`, so `"\{{x}}"` is the text `{{x}}`. Single-quoted strings
stay as written.

### Declarations

Three words declare instead of adding an operation to the chain, each
once per file, in this order by convention (see [Includes](#includes) for
`inc:`):

```
inc:
    - lib/text.dos
def:
    name="value"
    num=1234.5
    debug=false
    home=$HOME
    port=${PORT:8080}
    year=exec: date +%Y
    service=fromYAML: '''
        name: api
        ports: [80, 443]
        '''
ops:
    name: param1; param2
        ...body, indented...
    other
        ...
```

- `def` declares constants, once per document (a second `def:` is an
  error). `def:` stands alone on its line, and each line indented below it
  is one `name=value`, without `- `; there is no one-line form. The value
  is one of:

  | Value | Is |
  |---|---|
  | `"a string"`, `123`, `-1.5`, `true`, `[1, 2]`, `{"k": "v"}` | a literal, see [Literals](#values) |
  | `def.n * 2`, `"{{def.host}}:{{def.port}}"`, `{url: def.api, n: def.n}` | an expression, worked out when the run starts with the constants above it (`it` and `ctx` are empty) |
  | `$NAME`, `${NAME}` | the environment variable `NAME` when the run starts, as a string; an unset one is an error |
  | `${NAME:<default>}` | the same, with a default for when `NAME` is unset or empty: a literal, `${PORT:8080}`, `${HOST:"localhost"}`, `${TAGS:["a", "b"]}`. The default gives the variable's kind: with `${PORT:8080}`, `PORT` must be a number. Unlike the shell's `${NAME:-default}`, no `-`: a negative number goes after a blank, `${OFFSET: -1}` |
  | `exec: date +%Y`, `map: def.n * 2`, `ops.load` | an operation line, which works out the value when the run starts: its one item, or a list of all its items; none is an error |
  | `fromYAML: '''`, `fromJSON: '''`, `exec: '''` | an operation line that opens a `'''` value: the lines below it, up to `'''`, are its text. This is how multi-line YAML, JSON or a script goes into a constant |

  An operation line starts with `word:` or `ops.<name>`; anything else is a
  literal or an expression, and one that does not compile is an error. A
  bare word is neither: a string is written in quotes. Constants are worked out in the order they
  are declared, so an operation line reads the constants above it, not those
  below. A command there has effects like any other: previews ask first.
  `defops run -def name=value` overrides a constant (its operation line then
  does not run), and only declared names can be overridden. The value takes
  the kind of the constant: for one declared as a `"string"` (or a `$NAME`
  without a default of another kind), the text as written, so quotes are
  optional and `-def version=1.10` stays the text `1.10`; for any other, a
  literal of its kind, so `-def size=abc` is an error when `size=2` is
  declared. Steps read a constant as `def.<name>` (in a shell line,
  `$def_<name>`), everywhere: in the chain, in sub-chains and in declared
  operations.
  Constants are read-only, and they are not in `ctx`.
- `ops` declares reusable operations. `ops:` stands alone, once per document;
  each operation is declared on a line indented below it, `name: param1;
  param2` (or `name` without params), with its body indented below that.
  There are no short forms: `ops: name; params` is refused with a hint, and
  the params go on the declaration's line, not on `- ` lines. A chain
  calls an operation as `ops.<name>`, so where an operation comes from is
  always clear: `ops.name: param1 = <value>; param2 = <value>`, or each
  param on a `- ` line (see [Params](#params)). A param may have a default,
  `name: path; query = {}`, and is then optional; the others are required.
  An operation without params is called as `ops.name` alone. The body reads
  the params by name, see [Declared operations](#declared-operations-ops).

A step that reads a constant or calls an operation that is not declared is an
error, found before anything runs: `defops check` and `defops run` refuse the
document. Such a name is often one that was just renamed. `defops edit` keeps
the edit, so the rename can be finished in the next ones, and shows the
error after each change until it is fixed.

The same holds for what lines still to be written may fix: a required param
not given yet, or a `parallel` or `fanout` without the steps indented below
it yet. The editor marks such lines with a red `✗`
in the margin, and with the focus on one, tells what is wrong; the document
does not run until they are fixed.

## it and ctx

Every step sees three names, and in the body of a declared operation also
its params (see [Declared operations](#declared-operations-ops)), and after
a sidechain the name it binds (see [Sidechains](#sidechains)):

- `it`: the current item's value. It is read-only: `map` is how an item
  changes, and `set: it = ...` is an error.
- `ctx`: the context, a map of named values. There is one per chain level, not
  per item. It starts empty (in a declared operation too) and holds whatever
  `set` puts there. Every step of the chain shares it, so what `set` puts in
  `ctx` for one item, the next items see.
- `def`: the constants declared under `def:`, read-only and the same in
  every chain and declared operation: `def.size`. `set: def.size = ...` is an error.

`ctx.name` reads a value, and `set` writes one with the same notation:

```
set: ctx.total = it.price * it.count
filter: ctx.total > 100
```

Because `ctx` lives as long as the chain runs, it can collect across items:

```
set: ctx.seen = {}
    - ctx.order = []
values: "b"; "a"; "b"
set: ctx.seen[it] = (ctx.seen[it] ?? 0) + 1
    - ctx.order += it
count
map: {"counts": ctx.seen, "order": ctx.order}
```

Reading `ctx.name` when there's no `name` in `ctx` is an error, so a typo or
a value from outside the current scope can't go unnoticed. `ctx?.name` reads
an optional value (nil when missing), for example
`ctx?.limit ?? 10`. The same holds for `def.name` and `def?.name`.

What `set` can write:

| Line | Effect |
|---|---|
| `ctx.name = <expr>` | bind a name, new or existing; `[]` is an empty list, `{}` an empty map |
| `ctx.name += <expr>` | append to a list (a list value is one element), add to a number, join to a string |
| `ctx.map[<key>] = <expr>`, `ctx.map.key = <expr>` | set a key of a map; keys are strings |
| `ctx.list[<n>] = <expr>` | replace an element; `-1` is the last one. `+=` is how a list grows |
| `ctx.a.b[0].c += <expr>` | paths go to any depth |

- **Names must exist:** everything on the path but the last map key must exist,
  and so must the target of `+=`. A missing name, key or position is an error,
  as when reading.
- **Lines run in order:** each `- ` line sees what the lines before it set.
- **Always `ctx.<name>`:** a ctx name is written the same way when set as
  when read, so `set: id = ...` is an error (write `set: ctx.id = ...`).
  `it`, `ctx` and `def` are reserved names, so `set: it = ...`, `ctx.it`
  and a constant named `def` are errors too, and `it` always means the item.
  A declared operation's params are read-only as well: `set: factor = ...`
  is an error in its body.
- **Values never change in place:** setting inside a list or map copies it.
  So a value from the item (`set: ctx.m = it`, then `ctx.m.a = 1`) changes in
  `ctx` only, never in the item.

Operations such as `map`, `filter` and `sort` take an
[expr-lang](https://expr-lang.org/docs/language-definition) expression, which
uses Go-like syntax.

**Functions.** An expression can call functions: expr-lang's builtins, plus
four of DefOpS's own. The ones used most:

| For | Functions |
|---|---|
| Text | `upper(s)`, `lower(s)`, `trim(s)`, `trimPrefix(s, p)`, `trimSuffix(s, p)`, `split(s, sep)`, `replace(s, old, new)`, `repeat(s, n)`, `indexOf(s, sub)`, `hasPrefix(s, p)`, `hasSuffix(s, p)` |
| Numbers | `abs(x)`, `round(x)`, `floor(x)`, `ceil(x)`, `max(a, b)`, `min(a, b)` |
| Conversion | `str(x)`, `string(x)`, `int(x)`, `float(x)`, `type(x)` |
| Lists | `len(l)`, `first(l)`, `last(l)`, `take(l, n)`, `reverse(l)`, `sort(l)`, `uniq(l)`, `concat(a, b, ...)`, `flatten(l)`, `join(l, sep)`, `sum(l)`, `mean(l)` |
| Lists, with a predicate | `filter(l, # > 1)`, `map(l, # * 2)`, `count(l, # > 1)`, `any(l, # > 1)`, `all(l, # > 0)`, `find(l, # > 1)`, `groupBy(l, # % 2)`, `sortBy(l, .name)` |
| Maps | `keys(m)`, `values(m)`, `merge(a, b, ...)`, `toPairs(m)`, `fromPairs(l)`, `get(m, key)` |
| Encoding | `toJSON(x)`, `fromJSON(s)`, `toBase64(s)`, `fromBase64(s)` |
| Time | `now()`, `date(s)`, `duration(s)` |
| Formatting | `sprintf(format, args...)` |

- `str(x)` (DefOpS's own) is the text form of `x`, the way values are printed
  everywhere: numbers as written, lists and maps as JSON. `string(x)` is
  expr-lang's, with Go's formatting.
- `sprintf(format, args...)` (DefOpS's own) is Go's `fmt.Sprintf`, with lists
  and maps formatted as JSON: `sprintf("%03d", it)`.
- `merge(a, b, ...)` and `concat(a, b, ...)` (DefOpS's own) merge maps, later
  keys winning, and join lists. Both skip `nil`, so an optional part needs no
  `??`: `map: merge(it, {seen: true})` adds a key to a map item,
  `headers = merge(def.headers, ctx?.extra)` adds headers if there are any.
- The functions with a predicate work on one list, inside an expression.
  In the predicate, `#` is the list's element and `.name` a field of it;
  both exist only there. Some of these functions share a name with an
  operation, but they are not the same thing:

  ```
  # the operation: keeps or drops the item
  filter: len(it.users) > 0
  # the function: still one item, now the list of users over 30
  map: filter(it.users, .age > 30)
  # the function: the item becomes the list of their names
  map: map(it, #.name)
  ```

  The operations `map:` and `filter:` work on the stream, one item at a
  time, which is always `it`.

The rest are in expr-lang's
[builtin list](https://expr-lang.org/docs/language-definition#builtin-functions).

`map` and `print` differ in what happens to the stream:

- `map: "id=" + str(it)` replaces the item's value with the result.
- `print` writes a line to stdout and passes the item on unchanged, value
  and `ctx`. It prints one of:
  - a value: `print: ctx.user` prints its text form, with lists and maps
    (`print: ctx` too) as JSON;
  - a format and its arguments: `print: "id=%v (%s)", it, ctx.name`, like
    Go's `fmt.Sprintf`. The format comes first and must be a
    `"string literal"`, so data is never taken for formatting verbs. `%s`,
    `%v` and `%q` take any value in its text form; `%d`, `%.2f`, `%x` and the
    other verbs work as in Go;
  - without arguments, the item.

Only operations that take an expression evaluate one, and the `{{ }}` parts
of a `"double-quoted"` string in one (see [Templates](#params)). A shell line
has no placeholders: it reads `it`, `ctx` and the constants through
environment variables (see [Shell commands](#shell-commands)).

## Sub-chains and ctx

```
range: 1..4
    set: ctx.base = it
    map: 1..ctx.base
    flatten
    map: it * it
    sum
map: "sum of squares: " + str(it)
```

Commands indented below a step form its sub-chain:

- **Per item:** the sub-chain runs once for every item the step emits. So
  `sum` above adds up one row at a time: 1, 5, 14, 30.
- **ctx copied in:** each run gets a copy of the outer `ctx` as it is at that
  moment. Anything it sets stays in the copy: `ctx.base` doesn't exist after
  the sub-chain, and each run starts again from the outer `ctx`.
- **Results continue:** what the sub-chain emits flows on to the next step of
  the outer chain, which goes on with its own `ctx`.
- **Names go in, not out:** the sub-chain sees the names sidechains bound
  before it (see [Sidechains](#sidechains)); those it binds itself stay
  inside.

So `ctx` is passed down a chain level by reference and into an indented chain
as a copy. Each run of a document (`defops run`, each preview) starts with a
fresh, empty `ctx`.

## Sidechains

`peek` runs steps for their effects and drops what they emit. `sidechain`
runs steps for their result and keeps it under a name, next to `it`:

```
values: {"name": "web"}; {"name": "db"}
sidechain: size
    exec: docker inspect --size --format '{{.SizeRootFs}}' "$it_name"
    map: int(trim(size))
print: "{{it.name}}: {{size / 1000000}} MB"
```

- **An event is `it` plus names.** `it` is the default name of what flows.
  A sidechain adds a name to each event that passes it; the steps after it
  read the name by itself, like a param (`size`, `$size` in a shell line).
  `it` is unchanged.
- **Inside, what flows has the sidechain's name.** The steps indented below
  it start with the item's value and read what flows as `size`; `it` stays
  the item they run for, at every step. So `exec` above gets the item on
  stdin and reads `$it_name`, and `map` turns its output into a number.
  They get a copy of `ctx`, as a sub-chain does.
- **Per item, 1 or n events come out**:

  | The steps inside emit, per item | After the sidechain |
  |---|---|
  | one value | one event: `it` and `size` |
  | several values | one event per value, all with the same `it` |
  | nothing (`filter` dropped it) | one event, with `size` nil: write `size ?? 0` where a number is needed |

  A sidechain runs for one item at a time, so it never combines items: an
  aggregation inside (`count`, `sum`, `collect`, `first`, ...) gives one
  value per item. `defops check` and the editor note a sidechain whose steps
  may emit several values per item (`lines`, `split`, `flatten`, `select`,
  `values: "a"; "b"`, ...), since each turns into an event of its own. End it
  with `collect` for one list, or `first` for one value, if that is what
  is meant. To run steps without any events coming out, use `peek`.
- **Where a name is seen:** by the steps after the sidechain on its level,
  and in the chains indented below them, other sidechains included (inside
  a nested sidechain, the outer one's name is the value that went in). Not
  before it, not after the level ends (a name bound in a sub-chain stays
  there), and not in the body of a declared operation, which sees `it` and
  its params; the events it emits keep their names for the steps after the
  call.
- **Aggregations end the names of their level.** An aggregate operation
  (`count`, `sum`, `collect`, ...) folds many events into one, which has
  no single `size`: after it, the names bound on its level are gone, and
  reading one is an error when the document loads. Names from outside the
  level stay: inside a sidechain, they are the same for all its events.
  Per-item operations keep the names: `map`, `filter`, `sort`, `limit`,
  `distinct` (which compares `it` only), `lines` (each line gets them),
  and so on.
- **The name** is one a param could have: not `it`, `ctx`, `def`, an
  expression function or word (`len`, `in`, ...), and it may not start
  with `it_`, `ctx_` or `def_`. It may not be known at that point already
  (a param, another sidechain's name), nor an environment variable, which
  a shell line would read as `$name` too.
- The editor's preview shows an event's names after its value:
  `= {"name":"web"}    with size=24000000`.

## Declared operations (ops)

```
ops:
    times: factor
        map: it * factor

range: 1..3
ops.times: factor = it + 1
```

A call passes the caller's item value as `it`, and the params, each worked
out in the caller's view (a default too, so `key = it.id` reads the
caller's item). The body reads them by name, the way the call writes them:

| In the body | Is |
|---|---|
| `factor` | a param: read-only, the same for the whole call |
| `it` | the item, as everywhere |
| `ctx.<name>` | the body's own context: it starts empty |
| `def.<name>` | a constant, as everywhere |

- **Only in its own body:** a param is visible in the body of the operation
  that declares it, its sub-chains included, and nowhere else: not in the
  chain, not in another operation it calls. To pass it on, give it as a
  param: `ops.times: factor = n`.
- **Read-only:** to work with a changed value, set a ctx name,
  `set: ctx.double = factor * 2`.
- **Reserved names:** since a param is read by its bare name, it can't be
  named like a function or a word of expressions (`len`, `map`, `count`,
  `in`, `not`, ...), nor start with `ctx_` or `def_`, which shell lines use
  (see [Shell commands](#shell-commands)). Such a declaration is an error
  that says so.
- In a shell line, a param is `$factor`.

The operation can't see the caller's `ctx`, and nothing it sets comes back
out. Declared
operations can call each other, as `ops.<name>` too, but not themselves. One
can't take the name of a builtin or of another declared operation, not even
before it has a body: the editor doesn't accept such a line, nor add lines
to it, until the name is changed. Calling one without `ops.` is an error.

## Includes

```
inc:
    - lib/text.dos
    - /shared/http.dos

values: "hello"; "world"
ops.shout
```

`inc:` brings in the constants and the declared operations of other `.dos`
files, to share them between documents. It stands alone, once per file, with
one `- path` per line indented below it.

- **Paths** are relative to the file that names them, or absolute (`~/` is
  the home directory).
- **What comes in:** the file's `def:` constants and `ops:` operations, used
  like the document's own: `def.<name>`, `ops.<name>`, `-def name=value` to
  override one. A file's own chain does not run when it is included, so a
  library can keep a chain that shows what it offers when it runs on its
  own.
- **Nested:** an included file can include others, relative to itself. Each
  file comes in once, the files it includes before it; a file that includes
  itself, through others, is an error.
- **Names:** a constant or operation name is declared once across all the
  files; the same name in two of them is an error that names both places.
- **Errors** in an included file name it: `lib/text.dos: line 3: ...`.
- `defops run` and `defops check` refuse a file that cannot be included. `defops
  edit` reports it, like an undeclared name, so a document whose library
  moved still opens and can be fixed.

## Shell commands

`exec` runs once per incoming item; at the start of a chain, it runs once.

- **The line:** everything after the colon, taken as written and run with
  `sh -c`. It is never split, so `;` works as in any shell:
  `exec: for i in 1 2 3; do echo "$i"; done`. Write longer scripts as a
  `'''` block.
- **Input:** the item's value, as text, is the command's stdin.
- **Environment:** the names of expressions are environment variables, with
  `_` for the `.`:

  | In an expression | In a shell line |
  |---|---|
  | `it` | `$it` |
  | `it.name` (a field of a map item) | `$it_name` |
  | `ctx.name` | `$ctx_name` |
  | `def.name` | `$def_name` |
  | `factor` (a param, in a declared operation) | `$factor` |
  | `size`, `size.k` (a sidechain's name) | `$size`, `$size_k` |

  `exec: curl -sf "$def_api/users/$ctx_id" | jq .name`. The shell does the
  quoting, so a value can't change the command line. Lists and maps come as
  JSON. Of a map item, each field whose name a shell can read (letters,
  digits, `_`) is there; one level only: `$it_name`, not `$it_a_b` for
  `it.a.b`. The same goes for a sidechain's name. In a sidechain, `$it` is
  the item it runs for and stdin is what flows there.
- **Output:** stdout becomes the item's new value, with a single trailing
  newline removed. Use `lines`, `split`, `fromJSON` or `fromYAML` to
  reshape it.
- **Failure:** a non-zero exit stops the run with an error naming the step's
  line.

Commands and relative paths resolve against the `.dos` file's directory.

## Operations

`defops ops` prints the full list with value syntax.

| Kind | Operations |
|---|---|
| Initiating | `range`, `values`, `read`, `exec`, `http` |
| Intermediate | `map`, `print`, `set`, `prompt`, `filter`, `select`, `fromJSON`, `fromYAML`, `toJSON`, `toYAML`, `lines`, `split`, `flatten`, `write` |
| Intermediate, stateful | `distinct`, `skip`, `last`, `sort`, `reverse` |
| Short-circuit | `limit`, `takeWhile`, `first`, `anyMatch`, `allMatch`, `noneMatch` |
| Flow | `peek`, `sidechain`, `pause`, `repeatIf`, `parallel`, `fanout` |
| Aggregate | `count`, `sum`, `min`, `max`, `collect`, `join`, `groupBy`, `reduce`, `discard` |

**Side effects: peek.** `exec` and `http` replace the item with what they
return. To run them, or any other steps, only for what they do, indent them
below `peek`:

```
values: 1; 2; 3
peek
    exec: curl -sf -X POST "$def_api/audit" -d "$it"
map: it * 10
```

- **Per item:** the steps below `peek` run for each item, like a sub-chain:
  they see `it`, a copy of `ctx` and, in a declared operation, its params.
- **Nothing comes back:** what they emit is dropped, and what they `set`
  stays inside. The item passes on unchanged once they are done, so the
  order of effects follows the items.
- **Errors count:** an error in the steps below `peek` stops the run, like
  anywhere else.
- `peek` takes no values and needs steps indented below it; the editor keeps
  it as a draft until they are there.
- To keep what the steps return, under a name next to `it`, use
  `sidechain` (see [Sidechains](#sidechains)).

**Asking: prompt.** `prompt` asks a question per item and puts the answer
into `ctx`, as `ctx.answer` unless `into` names another. The item passes on
unchanged, so what follows decides with the answer:

```
prompt: ask = "remove {{it.name}}?"; type = "yes/no/all/quit"; default = "n"
filter: ctx.answer

prompt: ask = "keep {{it.name}} how many days?"; type = "integer"; into = "days"
    - default = 7
    - valid = # > 0 && # <= 30
```

| Param | Is | Default |
|---|---|---|
| `ask` | the question, per item, with `{{ }}` | required |
| `into` | the ctx name that gets the answer, a literal: `into = "days"` sets `ctx.days` | `"answer"` |
| `type` | the kind of answer, see below; a literal | |
| `options` | answers to choose from, instead of a type: a list or a map | |
| `multiple` | with a list of options, several answers separated by commas; the answer is a list | `false` |
| `default` | the answer for a plain Enter, and wherever nothing is asked; per item | |
| `valid` | a condition the answer must meet, with `#` as the answer, as in the predicates of list functions: `# > 0` | |
| `retry` | ask again after a wrong answer; `false` makes it an error | `true` |

Exactly one of `type` and `options` is given:

| Answer | Typed as | `ctx` gets |
|---|---|---|
| `type = "yes/no"` | `y`, `n`, `yes`, `no` | `true` or `false` |
| `type = "yes/no/all/quit"` | also `a`/`all` and `q`/`quit`, which answer yes or no for this item and all later ones, without asking again | `true` or `false` |
| `type = "string"`, `"integer"`, `"float"`, `"bool"` | free text, read as that type | the value |
| `options = ["staging", "production"]` | the number shown, or the text | the option |
| `options = {"1": "remove it", "2": "keep it"}` | the key, or the text; shown in the order of the keys | the key |

An answer that doesn't read as the type, isn't one of the options or fails
`valid` is wrong: it is asked again with the reason, or stops the run with
`retry = false`. A plain Enter gives the `default`; without one, the
question must be answered. The default is checked like an answer.

Where the answers come from:

| Run | Prompts |
|---|---|
| `defops cli <file>` | ask on the terminal. The question is written to and the answer read from the terminal itself, so `defops cli file > out.txt` still asks. Without a terminal, `defops cli` is an error. |
| `defops run <file>` | take their defaults and ask nothing. A prompt without a default is an error when the file loads, before anything runs. |
| `defops check`, editor previews | take their defaults; a prompt without one is fine for `check`, and a preview stops there, waiting for an answer. |

**HTTP.** `http` sends a request per item (once at the start of a chain) and
emits the response body as text; follow it with `fromJSON`. Its params:

| Param | Type | Default | Is |
|---|---|---|---|
| `url` | string | required | the URL; `http://` or `https://` |
| `method` | `GET`, `HEAD`, `POST`, `PUT`, `PATCH`, `DELETE`, `OPTIONS` | `GET`, or `POST` with a body | case is ignored |
| `query` | map | | query params, added to those of the URL; a list value repeats the param |
| `headers` | map | | request headers; a list value repeats the header |
| `body` | any | | a string is sent as it is; a map or list as JSON, with `content-type: application/json` unless given |
| `fail` | bool | `true` | a status of 400 or more is an error, with the start of the body |
| `response` | `"body"`, `"full"` | `"body"` | `full` emits `{status, headers, body}`, header names in lower case |
| `timeout` | duration | `"30s"` | for the whole request, redirects included |
| `cookies` | string | | a cookie file in curl's format, read and updated; without it, the requests of a run share their cookies in memory (a login in a constant counts for the chain) |

In previews, a request whose method is written as `GET` or `HEAD` (or that
has neither method nor body) runs without asking, cached like any effect;
any other asks first. See `examples/11-http.dos`.

**JSON and YAML.** `fromJSON` parses each item's text as JSON, `fromYAML`
as YAML, emitting one item per YAML document (`---` separates them). Given
the text after the colon, they parse that instead and emit what it holds,
so no `values:` is needed before them. Like an initiating operation, they
then emit it once at the start of a chain, and once per incoming item
elsewhere. The text is taken as written (a `;` does not split it), each
`- ` line is one more text, and a `'''` value holds a longer one. A given
text that does not parse is an error when the document loads.

```
fromYAML: '''
    name: defops
    tags: [stream, shell]
    '''
map: it.name + " " + join(it.tags, ",")

fromJSON: {"ids": [1, 2, 3]}
map: it.ids
flatten
```

YAML gives the same kinds of values as JSON: dates and times stay the text
they are written as, and keys that are not text (`1: one`) become text.
Unlike JSON numbers, which are all decimals, YAML integers stay integers.

**Selecting parts.** `select` picks parts of a structured value (parsed
JSON or YAML, or lists and maps built with `map`), each part one item:

| Selector | Selects |
|---|---|
| `.` | the item itself |
| `.a.b.c` | a path of map keys (the leading `.` may be left out: `a.b`) |
| `.a.(b\|c)` | several keys: the value of each, one item per key |
| `.*` | every child, whatever the structure: each value of a map (in key order), each element of a list |
| `.list[]` | every element of a list |
| `.list[2]`, `.list[-1]` | one element; a negative index counts from the end |
| `.list[1:3]`, `.list[:2]`, `.list[1:]` | the elements from the first index (inclusive) to the second (exclusive); a missing start is 0, a missing end the end of the list, and negative ones count from the end |
| `.map{}` | every entry of a map, as `{key, value}` (`it.key`, `it.value` after it), sorted by key |
| `.map{b}`, `.map{(b\|c)}` | the entries of some keys, in the order given |

Steps combine: `.users[].name` is the name of every user, `.users[0]{(name|age)}`
the entries of two keys of the first one, and `.*[1]{}` the entries of the
second element under every top-level key. A name with a blank, a `"` or one of
`. * [ ] { } ( ) |` in it is written in double quotes, with Go escapes:
`.meta."page size"`, `.headers{("Content-Type"|"X-Id")}`. A key or index that
is not there selects nothing, so `.(a|b)` emits only the keys that exist and
`.a.b` nothing when `a` is missing. Selecting from a value of another kind,
such as a key of a list, is an error, except below a `*`: it takes whatever is
there, so `.*[1]` skips the top-level values that are not lists. Several selectors, on `- ` lines, emit
their parts one after the other.

```
fromJSON: {"users": [{"name": "ann", "age": 31}, {"name": "bob", "age": 27}]}
# the last user's name: bob
select: .users[-1].name
```

**Pausing and repeating.** `pause` waits before passing each item on:
`pause: 1000` for one second, `pause: 50..100` for a random 50 to 100
milliseconds (both inclusive).

`repeatIf` repeats the whole chain while its `predicate` is true:

```
pause: 1000
http: url = "{{def.base}}/job/42"
fromJSON
repeatIf: predicate = it.state != "done"; max = 30; timeout = "1m"
```

- For each item, the predicate is evaluated. If it is false, the item
  passes on. If it is true, the run stops: what runs is cancelled (commands
  too), and the chain runs again from the document's start, with a fresh,
  empty ctx. That holds for a `repeatIf` in a sub-chain or a declared operation,
  too.
- `max = <n>` allows at most n repeats; `timeout = "<duration>"` (such as
  `"30s"` or `"1m30s"`) allows repeating only so long after the first run
  started. One of them is required, so nothing repeats forever; with both,
  the first reached ends it. Past a limit, the run fails:
  `line 4: repeatIf: still true after 30 repeats`. Both are worked out when
  a repeat is due, so they may read constants: `max = def.tries`.
- `min = <n>` repeats at least n times, whatever the predicate says, such as
  to take several samples. It must be a whole number > 0 and less than
  `max`; it is not a limit, so `max` or `timeout` is still needed.
- Each run is new, so what changes between runs comes from outside: a
  command's output, a file, the time. Use `pause` to wait between tries.
- Items that went past `repeatIf` before it stopped a run were passed on
  already, and the next run passes them again. Put `repeatIf` before the steps
  that should see only the run that holds.
- In the editor's preview, a repeat starts the sample over, so it shows the
  last run, and the title tells how many repeats it took. Commands with
  effects run again in each repeat instead of coming from the preview's
  cache.

**Parallel lanes.** `parallel: lanes = <n>` runs the steps indented below
it in n lanes at the same time. Each item goes to one lane, the first that
is free; what the lanes emit goes on as one stream, in no particular order.

```
range: 1..8
# 4 lanes: the 8 commands take 2 seconds, not 8
parallel: lanes = 4
    exec: sleep 1; echo $((it * it))
map: int(it)
sum
```

**Branches: fanout.** `fanout` runs each step indented below it as a branch:
the step, with what is indented below it. What the branches emit goes on as
one stream. Which branches get an item is the param `receivers`:

- `"all"` (the default): every branch gets every item.
- `"single"`: each item goes to one branch, the first that is free.

The branches run at the same time. `sequential = true` runs them one after
the other instead, which holds the items until the input ends: with `"all"`
each branch gets all of them, with `"single"` the first branch the first
item, the second the second, and so on. Both params are written as
literals, since they shape the step when the document loads.

```
exec: curl -sf "$def_base/user/42"
fromJSON
fanout:
    map: it.name
    map: it.email
        map: lower(it)

# two mirrors share the downloads
fanout: receivers = "single"
    exec: curl -sf "$def_mirror1/$it"
    exec: curl -sf "$def_mirror2/$it"
```

With `"all"`, a branch's first step decides what goes on in it, so items can be
routed: `filter` by a condition, `select` by the parts of a structured item.

```
fanout:
    filter: it.kind == "image"
        exec: convert-image "$it"
    filter: it.kind != "image"
        print

fromJSON: {"users": [...], "orders": [...]}
fanout:
    select: .users[]
        map: "user " + it.name
    select: .orders[]
        map: "order " + str(it.id)
```

For both:

- Everything in a lane or branch runs there: an aggregate such as `count`
  gives one result per lane, `sort` and `distinct` see only their lane's
  items. Put them after the block to see all items: `parallel: lanes = 4`
  with `count` indented below it, then `sum`, counts everything.
- Each item enters a lane with a copy of ctx as it was when the item came,
  like a sub-chain. What `set` does in a lane stays in it; after the block,
  ctx is the chain's.
- The steps before and after the block run as usual, one item at a time. An
  error in a lane, a `limit` after the block or a cancelled run stops all
  lanes. `repeatIf` in a lane repeats the whole document.
- Blocks nest: a lane or a branch may hold a `parallel` or `fanout` of its
  own.
- What lanes print can interleave between lines, not within one.

Initiating operations run once per incoming item, so one in the middle of a
chain acts like a flat-map: `values: "a"; "b"` emits both values for each item.
Aggregate operations emit one result item, and steps after them work on that
result (`count`, then `map: it * 2`). `ctx` holds what `set` put there for
all the items before, so a result can be combined with it:
`count`, then `map: [it, ctx.seen]`.

## Building a chain interactively

`defops edit [file]` opens a full-screen editor for a document. The document is
on top and the preview of its output below it. Every change is checked
against the whole document, exactly as `defops check` would check the file. A
change that would make the document invalid is refused, and the editor stays
in the mode it was in, so the change can be fixed or cancelled. After each
change, the chain runs on a sample in the background. Every item shows with
the ctx values the chain set:

```
 defops · chain.dos * · F2 CHAIN · effects in previews: ask
     1  range: 1..3
▸    2  set: ctx.sq = it * it
     3  map: it + ctx.sq
── preview: 3 items ─────────────────────────────
  = 2    (ctx: sq=1)
  = 6    (ctx: sq=4)
  = 12   (ctx: sq=9)

↑↓ focus  e/⏎ edit  a/A add after/before  ⇧⏎ add at same level  d delete ...
```

**Colors.** The editor colors each part of a line by what it means, as
`lang.Highlight` tells: operation names in bold, `ops.` of a call in teal,
param names in green, constants pink (where declared, and as `def.<name>`),
`it` bold yellow, `ctx` bold blue with its names blue, strings light gray
with the `{{ }}` of a template bold orange, numbers and `true`/`false`/`nil`
tan, keys of maps, fields (`it.name`) and the names of a selector pale
green, functions pale cyan, comments gray italic, punctuation gray,
sections (`def:`, `ops:`, `inc:`) bold light purple and operators written as
words (`in`, `and`, `not`, ...) light purple. Sidechain names are colored like `it`, as what
they are: references to an event's values. In a shell line, `$it`, `$it_<field>`,
`$ctx_<name>`, `$def_<name>`, params and sidechain names take the colors of what they
hold. The focused lines are on a dark blue band, lines with a problem have
a red `✗` in the margin. The colors are 256-color codes, in one table
(`cmd/defops/theme.go`).

The editor works on units. A unit is an operation line together with the
lines that belong to it: its `- ` value lines (with the notes between them),
and its `'''` value. A unit is focused, edited, moved, copied and deleted
as a whole: moving an operation moves its value lines with it. Other lines
(notes, blank lines) are units of their own. A `def:` block is the
exception: its `def:` line and each constant, with its `'''` value, are
units of their own (see Views).
The editor has three modes.

**Views.** The editor shows one part of the document at a time: F2 the
chain (where it starts), F3 the operation declarations (each `ops:` with its
body), F4 the constants (`def:`), F5 the includes (`inc:`). A comment at the start of a line, and a
blank line, goes with the line below it, so a file's opening comment shows
with whatever comes first; at the end of the file, with no line below, a
comment goes to the chain, such as the chain's only operation commented out.
A comment indented into a body stays with it.
Hidden lines are one dim row for each part, such as `⋯ 3 lines of def:
(F4)` or `⋯ 2 lines of the chain (F2)`; line numbers stay those of the
file. The keys act on the units of the view: the focus steps through them,
and a move goes past them only. A line added or moved that belongs to
another part switches the view, with a message.
In F3 the `ops:` line is fixed: e on it does not edit it, a (or A) adds an
operation below it, and d, #, m and Tab act on the whole block. On an
operation declared under it, d, # and m take its body along (the last one
deleted takes `ops:` with it), and a move goes past the other operations. A
new line after an operation without a body starts at its body's level,
one after `ops:` at the level of the operations. Without operations, the
view shows an `ops:` row of its own, below `def:` and before the chain,
which works like the `def:` row below.
In F4 the focus steps through the `def:` line and each constant, with its
`'''` value. On a constant, e or Enter edits the `def:` block with the
cursor on it; a, A and Shift-Enter add a constant after or before it; d
deletes it (the last one takes `def:` with it); m moves it among the
constants. On the `def:` line, d, #, m and Tab act on the whole block, and a
(or A: nothing goes before `def:`) adds the first constant.
Without constants, the def: view shows a
`def:` row of its own, above the first operation and below the comments
that open the file: e, Enter or a on it starts its first constant, and the
`def:` line is written with it. Opening the view alone changes nothing.
When a `def:` unit is edited, the `def:` line is fixed: the cursor only
goes to its constants, and the last constant line cannot be removed. A
`def:` left without constants goes away. Below the document, the def: view
shows the constants' values instead of the chain's items, in their order:
`name = value`, strings in quotes, and for one an operation line works out,
which operation and line. F5 works like F4 for `inc:`: its row shows when
there is none, at the top of the file; each path is a unit of its own; Tab
completes paths relative to the file (directories, and `.dos` files with
what each declares, the file itself left out). Below the document, F5 lists
the files included, by which file, with their constants and operations, or
why they cannot be included. F1 shows the keys, like `?`. F2 to F5 work in
focus mode; an edit or a move ends first.

**Focus.** One unit is highlighted with `▸`. Keys act on it:

| Key | Does |
|---|---|
| ↑ ↓ (k j), Home End (g G), PgUp PgDn | move the focus |
| e, Enter | edit the unit |
| a, A | add a line after or before it. After a unit, the new line starts at the level of the operation above it. |
| Shift-Enter (Alt-Enter) | edit the unit with a new line at its end: a `- ` value line (after the last one's `'''` text, if it has one), or for an operation whose own value is a `'''` text, a line of it. Only for operations that take several values; after a note, a new line instead. On a constant, a new constant after it. |
| d | delete it |
| # | comment it out: all its lines, and the sub-chain indented below it (which would otherwise belong to the operation above). The commented-out lines stay one unit, and `#` again puts them back. |
| m | move it: ↑↓ move it past other units, Tab and Shift-Tab change its level, Enter accepts, Esc puts it back. While moving, it shows as `[ line ]`. |
| c | copy it: like move, for a copy placed below it |
| Tab, Shift-Tab | indent it one level in or out, as far as the levels that fit there |
| z, Z | undo, redo |
| y, n | allow or refuse a command with effects in previews, when the preview asks |
| Ctrl-S, Ctrl-R | save; run the document for real in the terminal (Enter comes back) |
| `:` | a command: `:w [file]`, `:load <file>`, `:effects ask\|on\|off`, `:run`, `:clear`, `:q`, `:q!` |
| F1 (?), F2, F3, F4, F5 | the keys; the chain; `ops:`; `def:`; `inc:` |
| q | quit (with unsaved changes, press q twice) |

**Edit.** The unit gets room above and below. A hint under the line says
what the operation expects, including the ctx names known there.

Each line has a fixed prefix that is not edited: its indentation, and `- `
for a value line. Value lines go one level below their operation, the lines
of a `'''` value one level below the line that opens it, and the closing
`'''` goes with them; the cursor skips it. Lines of a `'''` value keep their
indentation relative to each other. The lines of a list or map written over
several lines are edited the same way, the line that closes it included.

| Key | Does |
|---|---|
| Enter | accept. Right after `: '''` or `- '''` whose text is not there yet, it opens the text instead, with its closing `'''`. Likewise after a `[` or `{` that ends the line: a line for the first element, one step in, above the line that closes it. |
| Esc | cancel: the document stays as it was when the edit began, or when Shift-Enter last added a line |
| Shift-Enter (Alt-Enter) | add a line to the unit: in a `'''` text or a list or map, a new line of it, splitting the line at the cursor (at the end of the line that closes a list or map, the next value instead); on an operation line that opens a `'''` text, its first line; anywhere else, a new `- ` value line below (under `def:`, a constant line), after the `'''` text of the value or constant the cursor is on. What is there is accepted first, so Esc later drops only the new line. Before a value line it must be valid, otherwise the error shows and the cursor stays; an operation that takes no values (`count`, `flatten`, ...) gets none, and one that takes one value (`map`, `filter`, ...) takes it on its line. A value line left empty is dropped when accepting. |
| Tab | complete, like `.` (see below): on a new, empty line the operations, then an operation name, a ctx name, a shell word. A single candidate is inserted; several are listed after inserting what they share. Where there is nothing to complete and no text before the cursor, indent: the unit one level in. In a `'''` text's leading blanks, indent the line. |
| Shift-Tab | the unit one level out; in a `'''` text, the line |
| ← → ↑ ↓, Home End (Ctrl-A Ctrl-E), Alt-← Alt-→ | move the cursor; Home goes to the text after the indentation first |
| Backspace, Delete, Ctrl-W, Ctrl-U, Ctrl-K | delete a character, a word, to the start, to the end. At the start of an empty value line, Backspace removes the line; at the start of a line of a `'''` text, it joins it to the line above. |

Shift-Enter can only be told apart from Enter where the terminal reports it
(the kitty keyboard protocol: kitty, WezTerm, Ghostty, foot, recent iTerm2
and others). Alt-Enter does the same everywhere.

**`.` and Tab complete.** Once text is typed, Tab completes whatever is
being typed. No operation starts with a `.`. Typed where an operation
starts, `.` lists the operations instead of being typed. The list is grouped
by kind, has descriptions, and also offers the declared operations (as
`ops.<name>`) and the keywords. Typing on filters the list (`ra` leaves
`range`). After `ops`, `.` is typed and lists the declared operations to
call. After `ctx`, `.` is typed as usual
and lists the ctx names known there: the names `set` binds in the steps
above, in the same chain and the chains around it, and inside a declared operation only its
own sets. There, a name being typed also offers the params. After `def`, it lists the constants. In a list, Tab, Shift-Tab and the
arrows step through the candidates, Enter takes one and Esc closes it.

**`$` lists the constants.** In an expression (`map`, `filter`, the value
of `set`, an `ops.<name>` call's `param = ...`), `$` lists the constants declared
under `def:` anywhere in the document, with their values; taking one
writes `def.<name>` in place of the `$`. Typing on filters the list
(`$si`). Within a string literal, `$` is just typed. In a shell line, `$`
lists `$it`, the params, the ctx names as `$ctx_<name>` and the constants
as `$def_<name>`.

**Constant lines.** In a `def:` line, after `name=`, an operation line is
completed like one in the chain (`n=ex` and Tab gives `n=exec: `); for a
literal value, the hint lists what a value can be.

**Shell lines.** In `exec`'s shell line, once its text has
begun, and in the lines of an `exec` `'''` value, Tab completes the way a
shell does:

- the first word of a command (also after `|`, `;`, `&&`, `$(` and
  `A=1 `): shell builtins and the executables on `$PATH`;
- other words, and commands written with a `/`: files and directories. They
  are relative to the document's directory, and `~/` is your home directory.
  Hidden files show only after a `.`. Spaces and other special characters
  are escaped (`my\ file`), or kept inside an open quote (`"my file"`);
- after `$`: `it` and the ctx names known at that point.

A single match is inserted. Several are listed after inserting what they
share. In a line's leading blanks, Tab still indents. Completing a command's
subcommands or flags (`git che` to `checkout`) is not offered.

Whether ctx holds a name is known only when the chain runs. So
`map: ctx.nope + 1` is accepted, and the preview shows the error (`z` undoes
it).

**Effects.** A preview never runs an operation with effects (`exec`) without
asking. The preview pane asks once per command (`y` or `n`), and a changed
command asks again. Its results are cached per input, so the next previews
do not repeat the command. `:effects on` runs them without asking, and
`:effects off` never runs them. Ctrl-R runs the whole document for real,
without sample or cache.

**Piped input.** When input is not a terminal (`defops edit < lines.txt`), each
line read goes into the document, and `:` commands (`:e`, `:d`, `:u`,
`:preview`, `:run`, `:save`, ...) act on it. Nothing is asked: previews stop
before an operation with effects unless `:effects on` is given.

## Architecture

Dependencies point one way, from the CLI down to the core:

```
cmd/defops ──> lang ──> engine ──> spec   (.dos text -> document)
   │                   │   └──> op     (extension contract) ──> stream
   └──> ops ───────────┴──────> eval   (expressions, values, it/ctx) ──> stream
```

| Package | Responsibility | Knows nothing about |
|---|---|---|
| `stream` | `Item`, immutable `Vars`, `Stream`, `Stage`, and the generic operations (`Map`, `Filter`, `FlatMap`, `Limit`, `Aggregate`, `Each`, ...) | Everything else |
| `eval` | Expressions, `it`/`ctx`, the ctx of a chain level, `set` assignments, reading literal values | The document syntax, operations |
| `op` | `Def`, `Kind`, `Arg`, `Env`, `Registry` | The document syntax, the builtins |
| `spec` | Parsing `.dos` text into a tree of steps, structural checks | What operations mean, how their text is split |
| `engine` | Compiles a document against a registry, splits each operation's text by its input kind, resolves constants, enforces the scope borders, runs it | Specific operations |
| `ops` | The builtin operations | The document syntax |
| `lang` | Language services for building a document: line-by-line checks, previews with the effects policy and cache, completion and hints | Terminals, editors |
| `cmd/defops` | The command-line interface; `edit` is a full-screen editor (Bubble Tea) on top of `lang` | |

**Execution model.** A `Stream` is a function that pushes items to a callback
and stops when the callback returns `false`. That's how short-circuiting works
end to end: `limit: 3` after `exec` means the command runs only 3 times. Every
operation, whatever its kind, is a `Stage` (`Stream` to `Stream`), so stages
compose freely. Streams hold no state between runs, which is what lets
sub-chains and declared operations run once per item.

**Errors.** Every step is built when the document is loaded. Unknown
operations, wrong value counts, invalid expressions, references to anything
but `it`, `ctx` and `def`, constants and operations that are not declared,
missing params and operations that call themselves all fail before anything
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
prog, err := engine.New(reg, op.Env{}).LoadFile("chain.dos")
```

Set `Effects: true` on an operation that changes or reaches outside the
process (runs commands, writes files, calls the network): previews then ask
before running it.

An operation with `Nested: true` takes the steps indented below it as its own
body, through `arg.Compile()`, instead of the default sub-chain. The body
runs once per item it receives, each time with a copy of the ctx. That
is the hook for control-flow operations such as `switch`. `arg.Block()`
builds the steps as one chain on the stream instead, the way `parallel`
runs its lanes, and `arg.Branches()` one chain per indented step, as
`fanout` does.

## Open points

These are not decided yet:

- `prompt` puts its answer into `ctx` (`into`). Since `ctx` is shared by
  its level, a step that buffers or reorders items between the prompt and
  where the answer is read would see another item's answer; binding it to
  the event, like a sidechain's name, would not. To be revisited.
- Options for `sidechain`, such as how its values come out (`emit`: one,
  all, a list) or a `default` for none.
- Inline comments: only whole-line `#` comments today, because `#` is common in
  shell lines.
