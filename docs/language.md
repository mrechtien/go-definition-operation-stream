# DefOpS: language and architecture

See also [operations.md](operations.md), every operation and its params,
and [editor.md](editor.md), the full-screen editor.

DefOpS (definition operation streams) runs chains of operations written in
`.dos` files, with the `defops` command. Items flow through the chain as in a Java stream: initiating operations
produce them, intermediate operations filter and map them, and aggregate
operations fold them into one result. Shell commands are operations like any other, so existing tools (`curl`,
`jq`, database clients) plug straight into a chain.

```sh
go run ./cmd/defops run examples/01-basics.dos
go run ./cmd/defops run examples/02-shell.dos text="a b a"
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
- **Comments that describe:** the `#` lines right above a step, a
  declaration under `ops:` or a constant under `def:`, with no blank line in
  between, say what it is for. When a step fails, the message says it too,
  with what is above the nearest block around the step that has a comment:
  a step with a sub-chain, `peek`, `switch`, a `case`, `sidechain`,
  `fanout`, `parallel`, or the declaration of the operation it is in.

  ```
  # rotate the old backups
  peek
      # move .1 to .2
      exec: mv "$it.1" "$it.2"
  ```

  fails as `line 4: exec: command "mv …": exit status 1 (# move .1 to .2;
  in line 2: # rotate the old backups)`. A comment line that is a step
  commented out (`# map: it`, `# count`, `# - x`, `# ops.copy`) is not part
  of a description, so a description does not start with an operation's
  name and a colon: `# sort: newest first` reads as a step. The editor shows
  the comment above a declared operation when it completes `ops.`, and for a
  constant, `defops run` and `defops cli` show it when a value is missing.

### What an operation takes

Each operation declares how it reads the text after its colon. That keeps
responsibilities apart: data, code and shell lines never mix.

| Input | Operations | The text after the colon is |
|---|---|---|
| Values | `values`, `range`, `join`, `split`, `limit`, `skip`, `last`, `pause` | a list of literal values or constants (`def.<name>`), split at `;`. Values are never expressions. |
| Raw | `exec` | one piece of text, taken as written (a shell line). Never split. `exec` takes params on the `- ` lines below it, see [Shell commands](#shell-commands). |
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
   block is a string, the text as written. In `peek: exec: '''`, the block
   is the value of the operation line after `peek:` (see
   [Operations](#operations)).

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
params (`http`, `read`, `parallel`, `fanout`, `repeatIf`), calls of declared
operations with params, and `exec`, whose `- ` lines are its params. `def:` and `ops:` are sections, not operations: they stand alone on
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

**Reading what is piped in.** `stdin` emits what is piped into `defops run`
(or `defops cli`), with the params of `read` but its path:

```
# cat data.csv | defops run chain.dos
stdin: lines = true
skip: 1
map: split(it, ",")
```

- **Once per run:** what is piped in can be read once. A `stdin` that runs
  again in the same run, such as for a second item or in a repeat, is an
  error; read it at the start of the chain. Like `read` with `lines`, it
  reads part by part, so `limit` stops reading early.
- **Nothing piped in** is an error that says so, rather than a wait: a run
  whose input is the terminal, `defops check`, and editor previews, which
  never read stdin. Empty input (`< /dev/null`) is no error: it gives an
  empty string, or no lines.
- It works the same on every system; to read a file instead, use `read`.
  See `examples/13-stdin.dos`.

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
`exec` keeps its shell line after the colon and takes its params on `- `
lines only, one per line (see [Shell commands](#shell-commands)).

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
  the names sidechains bound before the step (see [Sidechains](#sidechains)),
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
  | nothing: `src` alone, without `=` | required: each run must be given a value, `src=/home/` after the file. It is text, as written, like `$NAME` |
  | `def.n * 2`, `"{{def.host}}:{{def.port}}"`, `{url: def.api, n: def.n}` | an expression, worked out when the run starts with the constants above it (`it` and `ctx` are empty) |
  | `$NAME`, `${NAME}` | the environment variable `NAME` when the run starts, as a string; an unset one is an error |
  | `${NAME:<default>}` | the same, with a default for when `NAME` is unset or empty: a literal, `${PORT:8080}`, `${HOST:"localhost"}`, `${TAGS:["a", "b"]}`. The default gives the variable's kind: with `${PORT:8080}`, `PORT` must be a number. Unlike the shell's `${NAME:-default}`, no `-`: a negative number goes after a blank, `${OFFSET: -1}` |
  | `$@` | the arguments after `--` on the command line, a list of strings, `[]` without any: `defops run backup.dos -- --dry-run -v` gives `["--dry-run", "-v"]` |
  | `exec: date +%Y`, `map: def.n * 2`, `ops.load` | an operation line, which works out the value when the run starts: its one item, or a list of all its items; none is an error |
  | `fromYAML: '''`, `fromJSON: '''`, `exec: '''` | an operation line that opens a `'''` value: the lines below it, up to `'''`, are its text. This is how multi-line YAML, JSON or a script goes into a constant |

  An operation line starts with `word:` or `ops.<name>`; anything else is a
  literal or an expression, and one that does not compile is an error. A
  bare word is neither: a string is written in quotes. Constants are worked out in the order they
  are declared, so an operation line reads the constants above it, not those
  below. A command there has effects like any other: previews ask first.
  `defops run <file> name=value` overrides a constant (its operation line
  then does not run), and only declared names can be overridden. Each
  `name=value` after the file is one override, as many as needed;
  `-def name=value` does the same, before or after the file. The value takes
  the kind of the constant: for one declared as a `"string"` (or a `$NAME`
  without a default of another kind), the text as written, so quotes are
  optional and `version=1.10` stays the text `1.10`; for any other, a
  literal of its kind, so `size=abc` is an error when `size=2` is
  declared, and a list is written as JSON: `hosts='["a", "b"]'`. Arguments
  after `--` go to the constant declared as `$@`, each one an element, so
  a command gets them as they were typed (`exec` with `- args = def.extra`);
  with no such constant, they are an error.

  A constant declared by its name alone has no value of its own: each run
  must be given one. `defops run` without it stops before anything runs
  and lists the missing ones, each with the `#` lines right above it in
  `def:` as its description; `defops cli` asks for them on the terminal;
  `defops check` passes. In the editor, previews take a value from the
  editor's session instead, never from the file (see
  [editor.md](editor.md)).

  ```
  def:
      # the folder to back up, such as /home/
      src
      # where the backups go: a folder below /backup
      dest
      keep=3
  ``` Steps read a constant as `def.<name>` (in a shell line,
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
DefOpS's own. The ones used most:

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
| Files | `exists(p)`, `isFile(p)`, `isDir(p)`, `glob(pattern)`, `stat(p)` |
| Paths | `joinPath(a, b, ...)`, `baseName(p)`, `dirName(p)` |

- `str(x)` (DefOpS's own) is the text form of `x`, the way values are printed
  everywhere: numbers as written, lists and maps as JSON. `string(x)` is
  expr-lang's, with Go's formatting.
- `sprintf(format, args...)` (DefOpS's own) is Go's `fmt.Sprintf`, with lists
  and maps formatted as JSON: `sprintf("%03d", it)`.
- `merge(a, b, ...)` and `concat(a, b, ...)` (DefOpS's own) merge maps, later
  keys winning, and join lists. Both skip `nil`, so an optional part needs no
  `??`: `map: merge(it, {seen: true})` adds a key to a map item,
  `headers = merge(def.headers, ctx?.extra)` adds headers if there are any.
- The file functions (DefOpS's own) look at the files, without a command:
  `exists(p)` is true if there is anything at `p`, `isFile(p)` if it is a
  file, `isDir(p)` if it is a folder (following links). `glob(pattern)` is
  the list of the paths that match, sorted, such as `glob("logs/*.log")`;
  none is `[]`. `stat(p)` is `{name, size, isDir, isFile, mode, modified}`,
  with `mode` such as `"0644"` and `modified` a time `date()` reads; it is
  `nil` if there is nothing at `p`, so `stat(p)?.size ?? 0` works.
  A relative path is read against the document's folder, as `exec`, `read`
  and `write` do, and a relative pattern gives relative paths.
  They work wherever an expression does: in `filter`, a `case`, a param,
  or a constant.

  ```
  switch
      case: isDir(def.dest + "/home.1")
          set: ctx.linkDest = ["--link-dest=" + def.dest + "/home.1"]
      default
          set: ctx.linkDest = []
  ```
- `joinPath(a, b, ...)`, `baseName(p)` and `dirName(p)` (DefOpS's own) work
  on a path as text, like Go's `filepath.Join`, `Base` and `Dir`.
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
  read the name by itself, like a param (`size`, `$size` in a shell line),
  in their expressions and in the params they take: `assert: predicate =
  size > 0`, `ops.report: bytes = size`. `it` is unchanged.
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
  like the document's own: `def.<name>`, `ops.<name>`, `name=value` after
  the file to override one. A file's own chain does not run when it is included, so a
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
- **Input:** the item's value, as text, is the command's stdin, unless
  the param `stdin` gives another (see [the params](#exec-params)).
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
  reshape it. stderr goes to the terminal as the command writes it.
- **Failure:** a non-zero exit stops the run with an error naming the step's
  line, unless the param `ok` lists it.

Commands and relative paths resolve against the `.dos` file's directory.

### exec params

The shell line stays after the colon, or in a `'''` block opened there;
`exec`'s params go on the `- ` lines below it, one per line, `name =
<value>`, as for any operation that takes params. All are optional:

```
exec: rsync "$@"
    - args = concat(def.flags, ["--link-dest={{it}}.1", def.src, it + ".0"])
    - ok = [0, 24]
    - output = "pass"
```

| Param | Default | Is |
|---|---|---|
| `args` | | a list: the shell line's `"$@"`, one argument per element as text, never split or quoted again; lists and maps come as JSON |
| `ok` | `[0]` | the exit codes that count as success; any other stops the run. With `output = "full"`, the message has the start of stderr |
| `output` | `"stdout"` | `stdout`: the item becomes stdout. `full`: the item becomes `{status, stdout, stderr}`, each text with a single trailing newline removed. `pass`: stdout and stderr go to the run's own as the command writes them, nothing is held, and the item passes on unchanged |
| `stdin` | the item | what the command reads, as text; `stdin = ""` gives it nothing. In a sidechain the default is what flows there, while `it` in the param is the item it runs for |
| `timeout` | | a duration such as `"5m"`: past it, the command is stopped and the run fails |

- **Arguments are data.** `args` is how values with blanks, or a list
  worked out per item, reach a command as separate arguments: the shell
  line reads them as `"$@"`, `$1`, `$2`. Building them with `concat` and
  conditions (`remote ? def.sshArgs : []`) keeps the shell line short.
- **Checking with a command.** `ok` and `output = "full"` together give the
  exit status as data, so a check does not stop the run:

  ```
  exec: test -d "$it.1"
      - ok = [0, 1]
      - output = "full"
  map: it.status == 0
  ```
- **Long running commands.** With `output = "pass"`, what a command writes
  shows as it comes, which suits `rsync -v` or a build. Like `print`, what
  the lanes of `parallel` pass can interleave.
- Each param is an expression worked out per item, so it may read `it`,
  `ctx`, constants and the names sidechains bound before the step.

## Operations

`defops ops` lists every operation with what it takes, and
[operations.md](operations.md), generated from the same definitions, has
them all with their params. The sections below tell how the ones that need
more than a line work.

**Side effects: peek.** `exec` and `http` replace the item with what they
return. To run them, or any other steps, only for what they do, indent them
below `peek`:

```
values: 1; 2; 3
peek
    exec: curl -sf -X POST "$def_api/audit" -d "$it"
map: it * 10
```

One step fits on `peek`'s own line: `peek: <operation line>` is `peek` with
that line indented below it, alone. What is written for the line belongs to
its operation: the `- ` lines below it, a `'''` value opened at its end, and
the steps indented below it, which run as that step's sub-chain:

```
peek: exec: curl -sf -X POST "$def_api/audit" -d "$it"
peek: exec: mkdir -p "$1"
    - args = [def.dir]
peek: exec: '''
    echo "$it" >> seen.log
    '''
peek: http: url = def.api + "/items"
    print: "sent {{it}}"
```

The last one prints what `http` returns, inside the `peek`; the item after
it is still the one before it. Several steps go below `peek`, the block
form, as before.

- **Per item:** the steps below `peek` run for each item, like a sub-chain:
  they see `it`, a copy of `ctx` and, in a declared operation, its params.
- **Nothing comes back:** what they emit is dropped, and what they `set`
  stays inside. The item passes on unchanged once they are done, so the
  order of effects follows the items.
- **Errors count:** an error in the steps below `peek` stops the run, like
  anywhere else.
- `peek` takes no other values: an operation line after its colon, or
  steps indented below it. Without either, the editor keeps it as a draft
  until they are there.
- To keep what the steps return, under a name next to `it`, use
  `sidechain` (see [Sidechains](#sidechains)).

**Choosing: switch.** `switch` runs, for each item, the steps of the first
case it fits:

```
set: ctx.failed = 0
exec: ls "$def_dir"
lines
switch
    case: hasSuffix(it, ".tmp")
        peek: exec: rm "$def_dir/$it"
        filter: false
    case: hasSuffix(it, ".log")
        sidechain: size
            exec: wc -c < "$def_dir/$it"
        map: "{{it}}: {{trim(size)}} bytes"
    case: it == "README"
    default
        set: ctx.failed += 1
        map: "unknown: {{it}}"
map: it + " (unknown so far: {{ctx.failed}})"
```

- **Cases:** each `case: <expr>` is a condition, which sees what a `filter`
  there would: `it`, `ctx`, the constants, params and sidechain names.
  `default` takes no expression and comes last, if at all. Below `switch`
  go only `case` and `default`, and they go nowhere else.
- **First one wins:** the cases are tried in order. Only the first one whose
  expression is true for the item runs, or `default` if none is.
- **What comes out:** the item goes into the case's steps, and what they
  emit goes on after the `switch`: nothing, if they filter it out; several
  items, if they make several. A case without steps passes the item on, and
  so does a `switch` without a case for it.
- **Order:** each item is done before the next one starts, so the items come
  out in the order they went in.
- **The same ctx:** unlike a sub-chain, the steps of a case go on with the
  `ctx` of the chain the `switch` is in. What they `set` is there after the
  `switch`, for the steps after it and for the next items. The names
  sidechains bind in a case stay in the case.
- **Per item:** the steps of a case run once for each item that comes in,
  as in `peek`. So `count` there counts that one item, and `sort` has only
  it to sort.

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

**Asserting.** `assert` checks each item: when its `predicate` is true, the
item passes on unchanged; when it is false, the run stops with the
`message`, which names the step's line:

```
http: url = def.api + "/health"; response = "full"
assert: predicate = it.status == 200; message = "health check: status {{it.status}}"
```

```
defops: line 2: assert: health check: status 503
```

- Both params are required. The predicate is an expression that must give
  `true` or `false`; the message is worked out per item, so it can tell
  which item failed.
- The run stops as any error stops it: commands are cancelled, lanes end,
  and `defops run` exits with 1. Items that passed before went on already;
  put `assert` before the steps that must not see a run that fails.
- An assertion counts in sub-chains, lanes and declared operations alike.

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
To send each item to the first branch whose condition it meets, in order,
use `switch`.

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

`defops edit [file] [name=value ...]` opens a full-screen editor for a document, with the
document on top and a live preview of its output below it. Every change is
checked as `defops check` would check the file, and commands with effects
run in previews only when allowed. [editor.md](editor.md) describes it.

## Logging

`run`, `cli` and `check` log to stderr; stdout carries only the data. Each
line is a level, a message and its details as `name=value`:

| Level | Turned on by | Logs |
|---|---|---|
| warn | always | notes on steps that may not be meant, e.g. a sidechain that may give several values per item |
| info | `-v`, or `DEFOPS_LOG=info` | each phase: `load`, `parse`, `parsed`, `include`, `compile`, `compiled`, `constants`, `run` (one per repeat), `repeat`, and at the end `finish` or `fail`; a constant that takes its `${NAME:default}` (`default`, with why: the variable is not set or empty) or a `name=value` from the command line (`override`) |
| debug | `-debug`, or `DEFOPS_LOG=debug` | also the declarations and steps as parsed, each constant's value, and every item each step emits, with the names bound to it and the ctx names that step changed; lines start with the time since defops started |

```
$ defops run examples/13-stdin.dos -v < examples/data/scores.csv
info  load file=examples/13-stdin.dos
info  parse lines=28
info  parsed constants=1 ops=0 steps=10 includes=0
info  compile constants=1 ops=0 steps=10
info  compiled took=469µs notes=0
info  constants count=1
info  run n=1
ada: 91 (passed)
...
3 passed, 1 failed
info  finish items=1 runs=1 took=666µs
```

With `-debug`, a step that changes ctx shows it on the item it emits:

```
  1.389ms debug item line=6 op=set value=2 ctx=n=2
  1.398ms debug item line=7 op=sidechain value=2 names=sq=4
```

A run that fails logs `fail` with its phase (`parse`, `compile` or `run`)
at info level, and ends with the one-line error as before, at every level.
`edit` does not log: its editor shows the same notes and errors.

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

`op.Env.Log` takes a `*slog.Logger` for the records of
[Logging](#logging); without one, nothing is logged.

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
