# DefOpS operations

The builtin operations, as `defops ops` lists them. This file is generated
from their definitions by `make docs` (`defops ops -md`): change the
definitions, not this file. [language.md](language.md) tells how they work
together.

## Initiating

### exec

`exec: <shell line>`

Run a shell line per item and emit its stdout; the item is its stdin, $it, $ctx_\<name>, $def_\<name> and params are in its environment.

Takes raw text, taken as written; takes params on the - lines below it, name = \<value>, one per line; has effects: previews ask before running it.

| Param | Is |
|---|---|
| `args` | a list · the shell line's "$@", one argument per element, never split: ["--link-dest=" + dir, def.src] |
| `ok` | a list · default [0] · the exit codes that count as success; any other stops the run |
| `output` | one of stdout, full, pass · default "stdout" · stdout: the item becomes stdout; full: {status, stdout, stderr}; pass: stdout and stderr go on as written, and the item passes on unchanged |
| `stdin` | any value · what the command reads, as text; by default the item (in a sidechain, what flows there); "" for nothing |
| `timeout` | a duration such as "30s" · how long the command may run, such as "5m"; past it, the command is stopped and the run fails |

### http

`http: url = "<url>"; <param> = <value> ...`

Send an HTTP request per item and emit the response body as text (follow with fromJSON); a status of 400 or more fails.

Takes params, name = \<value>; has effects: previews ask before running it.

| Param | Is |
|---|---|
| `url` | a string · required · the URL, with or without a query |
| `method` | one of GET, HEAD, POST, PUT, PATCH, DELETE, OPTIONS · GET, or POST when there is a body |
| `query` | a map · query params, added to the URL's: {page: 2, tag: ["a", "b"]} |
| `headers` | a map · request headers: {authorization: "Bearer {{def.token}}"} |
| `body` | any value · a string is sent as it is; a map or list as JSON, with content-type: application/json unless given |
| `fail` | true or false · default true · a status of 400 or more is an error |
| `response` | one of body, full · default "body" · body: the body as text; full: {status, headers, body} |
| `timeout` | a duration such as "30s" · default "30s" · how long a request may take, redirects included |
| `cookies` | a string · a cookie file (curl's format) to read and update; without it, the requests of a run share their cookies in memory |

### range

`range: <from>..<to>[..<step>]`

Emit the integers from..to, both inclusive; a bound or the step may be a constant: 1..def.n.

Takes values: literals or constants (def.\<name>), split at ;.

### read

`read: path = "<file>"; <param> = <value> ...`

Emit a file's content as one string, one item per line, or one item per separated part.

Takes params, name = \<value>.

| Param | Is |
|---|---|
| `path` | a string · default it · the file, relative to the document's folder; by default the item is the path |
| `lines` | true or false · default false · one item per line (\n or \r\n) |
| `separator` | a string · one item per part separated by it; a final separator adds no empty part |

### stdin

`stdin: [lines = true | separator = "<text>"]`

Emit what is piped into defops run or cli, as one string, one item per line, or one item per separated part; a run reads it once.

Takes params, name = \<value>.

| Param | Is |
|---|---|
| `lines` | true or false · default false · one item per line (\n or \r\n) |
| `separator` | a string · one item per part separated by it; a final separator adds no empty part |

### values

`values: <v1>; <v2>; ...`

Emit each value: "strings", numbers, true/false, JSON lists and objects, or def.\<name>, a constant.

Takes values: literals or constants (def.\<name>), split at ;.

## Intermediate

### assert

`assert: predicate = <expr>; message = "<text>"`

Check each item: if the predicate is true, the item passes on unchanged; if not, the run stops with the message.

Takes params, name = \<value>.

| Param | Is |
|---|---|
| `predicate` | true or false · required · an expression that must be true for the item: it.status == 200 |
| `message` | a string · required · what the run stops with, per item: "status {{it.status}} for {{it.url}}" |

### case

`case: <expr>`

A case of the switch it is indented directly below: if the expression is true for an item, and no case above it was, the steps indented below it run for the item; without steps, it passes on unchanged.

Takes an expression, evaluated per item; written only on a line indented directly below switch.

### default

`default`

The last clause of the switch it is indented directly below: the steps indented below it run for an item no case took.

Written only on a line indented directly below switch.

### distinct

`distinct: [key expr]`

Drop items whose value (or key) was seen before.

Takes an expression, evaluated per item; stateful: it needs more than the current item.

### fanout

`fanout: [receivers = "all" | "single"]; [sequential = true]`

Run each step indented below it, with the steps below that one, as a branch: every branch gets every item (all) or each item goes to one branch (single); what the branches emit goes on as one stream.

Takes params, name = \<value>; takes the steps indented below it.

| Param | Is |
|---|---|
| `receivers` | one of all, single · default "all" · which branches get an item: all, or a single one, the first free; a literal |
| `sequential` | true or false · default false · run the branches one after the other, not at once: the items are held until the input ends; a literal |

### filter

`filter: <expr>`

Keep items for which the expression is true.

Takes an expression, evaluated per item.

### flatten

`flatten`

Emit the elements of a list, or {key, value} entries of a map.

### fromJSON

`fromJSON: [json]`

Parse each value as JSON; given JSON, emit it parsed instead, one item per value (no source needed).

Takes raw text, taken as written.

### fromYAML

`fromYAML: [yaml]`

Parse each value as YAML, one item per document; given YAML, emit its documents instead (no source needed).

Takes raw text, taken as written.

### last

`last: <n>`

Pass only the last n items, once all items are in.

Takes values: literals or constants (def.\<name>), split at ;; stateful: it needs more than the current item.

### limit

`limit: <n>`

Pass the first n items, then stop.

Takes values: literals or constants (def.\<name>), split at ;; short-circuit: it may stop the steps before it early.

### lines

`lines`

Split each value into one item per line.

### map

`map: <expr>`

Replace each value with the result of the expression.

Takes an expression, evaluated per item.

### parallel

`parallel: lanes = <n>`

Run the steps indented below it in lanes at once, each item in one lane, the first free one; what the lanes emit goes on as one stream, in no particular order.

Takes params, name = \<value>; takes the steps indented below it.

| Param | Is |
|---|---|
| `lanes` | a number · required · how many lanes run at once, a literal |

### pause

`pause: <ms> | <min>..<max>`

Wait before passing each item on: so many milliseconds, or a random number of them from min to max.

Takes values: literals or constants (def.\<name>), split at ;.

### peek

`peek: [<operation line>]`

Run the steps indented below it per item, or the one operation line after its colon, for their effects (exec, http, print, ...): what they emit is dropped, and the item passes on unchanged once they are done.

Takes values: literals or constants (def.\<name>), split at ;; takes the steps indented below it.

### print

`print: [<expr> | "<format>", <expr>, ...]`

Print a value as text (lists and maps as JSON), or a line formatted like fmt.Sprintf; default: the item. The item passes on unchanged.

Takes an expression, evaluated per item.

### prompt

`prompt: ask = "<question>"; type = "<kind>" | options = <list or map>; into = "<ctx name>" (default "answer")`

Ask a question per item and put the answer into ctx; the item passes on unchanged. defops cli asks on the terminal; defops run and previews take the default.

Takes params, name = \<value>.

| Param | Is |
|---|---|
| `ask` | a string · required · the question, per item: "remove {{it.name}}?" |
| `type` | one of yes/no, yes/no/all/quit, string, integer, float, bool · the kind of answer, a literal; yes/no and yes/no/all/quit give true or false (all and quit answer the rest too); or give options |
| `options` | any value · the answers to choose from instead of a type: a list, answered by number or text (["staging", "production"]), or a map, answered by key ({"1": "remove it", "2": "keep it"}) |
| `multiple` | true or false · with a list of options, several answers at once, separated by commas; the answer is a list |
| `into` | a string · default "answer" · the ctx name that gets the answer, a literal: into = "remove" sets ctx.remove; by default ctx.answer |
| `default` | any value · the answer for a plain Enter, and wherever nothing is asked (defops run, previews), per item |
| `valid` | an expression of # · a condition the answer must meet, with # as the answer: # > 0 && # \<= 30 |
| `retry` | true or false · default true · ask again after a wrong answer; false makes it an error |

### repeatIf

`repeatIf: predicate = <expr>; max = <n> and/or timeout = "<duration>"; [min = <n>]`

If the predicate is true for an item, stop the run and run the chain again from its start, with a fresh ctx; at least min times, at most max times, or until timeout after the first run started. Other items pass on.

Takes params, name = \<value>.

| Param | Is |
|---|---|
| `predicate` | true or false · required · an expression: repeat if it is true for the item |
| `min` | a number · how many repeats there are at least, whatever the predicate says; a whole number > 0, less than max |
| `max` | a number · how many repeats are allowed, a whole number > 0 |
| `timeout` | a duration such as "30s" · how long after the first run started a repeat is still allowed, such as "30s" |

### reverse

`reverse`

Emit all items in reverse order.

Stateful: it needs more than the current item.

### select

`select: <selector>`

Select parts of structured values, one item each: . the item, .a.b a path, .(a|b) several keys, .* every value or element, .l[] .l[i] .l[i:j] list elements, .m{} .m{(k|j)} map entries as {key, value}; "quoted" names.

Takes raw text, taken as written.

### set

`set: ctx.<name> = | += <expr>`

Put a value into the chain's ctx, one per line: = binds, += appends or adds, ctx.\<name>[\<key>] = sets inside a list or map. it is read-only.

Takes an expression, evaluated per item.

### sidechain

`sidechain: <name>`

Run the steps indented below it per item, reading what flows there as \<name> (it stays the item); the item goes on with \<name> bound to what they emit: once per value they emit, once with nil if none.

Takes raw text, taken as written; takes the steps indented below it.

### skip

`skip: <n>`

Drop the first n items.

Takes values: literals or constants (def.\<name>), split at ;; stateful: it needs more than the current item.

### sort

`sort: [key expr]`

Sort all items by value or key, ascending.

Takes an expression, evaluated per item; stateful: it needs more than the current item.

### split

`split: [separator]`

Split each value at the separator (default: whitespace).

Takes values: literals or constants (def.\<name>), split at ;.

### switch

`switch`

Run, per item, the steps below the first case indented below it whose expression is true for it, or else those below default; with no case for it, the item passes on unchanged. The steps go on with the chain's ctx, so what they set stays after the switch.

Takes the steps indented below it.

### takeWhile

`takeWhile: <expr>`

Pass items while the expression is true, then stop.

Takes an expression, evaluated per item; short-circuit: it may stop the steps before it early.

### toJSON

`toJSON`

Encode each value as a JSON string.

### toYAML

`toYAML`

Encode each value as a YAML document, keys in order.

### write

`write: path = "<file>"; <param> = <value> ...`

Write each item to a file, as read reads it: the file is the item, or one line or one separated part per item; the item passes on unchanged.

Takes params, name = \<value>; has effects: previews ask before running it.

| Param | Is |
|---|---|
| `path` | a string · required · the file, relative to the document's folder; it may be computed per item: "{{it.name}}.json" |
| `lines` | true or false · default false · one line per item: the first item of a run starts the file afresh, the others are added, each ending with \n |
| `separator` | a string · one part per item, separated by it: the first item of a run starts the file afresh, the others are added after it; no separator at the end |

## Aggregate

### allMatch

`allMatch: <expr>`

True if the expression holds for every item.

Takes an expression, evaluated per item; short-circuit: it may stop the steps before it early.

### anyMatch

`anyMatch: <expr>`

True if the expression holds for some item.

Takes an expression, evaluated per item; short-circuit: it may stop the steps before it early.

### collect

`collect`

All values as one list.

### count

`count`

The number of items.

### discard

`discard`

Consume all items and emit nothing.

### first

`first: [expr]`

The first item (for which the expression is true).

Takes an expression, evaluated per item; short-circuit: it may stop the steps before it early.

### groupBy

`groupBy: <key expr>`

A map from key to the list of values with that key.

Takes an expression, evaluated per item.

### join

`join: [separator]`

All values as text, joined by the separator (default ", ").

Takes values: literals or constants (def.\<name>), split at ;.

### max

`max: [key expr]`

The item with the largest value (or key).

Takes an expression, evaluated per item.

### min

`min: [key expr]`

The item with the smallest value (or key).

Takes an expression, evaluated per item.

### noneMatch

`noneMatch: <expr>`

True if the expression holds for no item.

Takes an expression, evaluated per item; short-circuit: it may stop the steps before it early.

### reduce

`reduce: <expr>`

Fold the values, starting with the first; the expression sees the result so far as ctx.acc.

Takes an expression, evaluated per item.

### sum

`sum: [expr]`

The sum of the values (or of the expression).

Takes an expression, evaluated per item.
