# DefOpS: the editor

`defops edit` builds a document interactively, with completion and live
previews. [language.md](language.md) describes the language it edits.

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
which operation and line.

**Values for previews.** A constant declared without a value (`src` alone
under `def:`) has none in previews either, so the preview says which ones
it needs instead of running. v on a constant in F4 (or on the comment above
it) asks for a value: what previews and Ctrl-R give it, written as after
the file on the command line, `src=/home/` without the `src=`. An empty
answer takes it away. It works the same for a constant that has its own
value, to preview another one. The values belong to the editor's session:
they are never written to the file, and the def: view marks them as
`(preview value)`. `:value src=/home/` does the same as v, `:value src`
takes the value away, `:value` lists them, and
`defops edit backup.dos src=/home/ dest=/tmp/b` starts with them. F5 works like F4 for `inc:`: its row shows when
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
| a, A | add a line after or before it. After a unit, the new line starts at the level of the operation above it, or one level in where it can only go there: below an operation that takes the steps indented below it (`sidechain`, `switch`, `peek` without a line after its colon, `fanout`, `parallel`), below `case:` and `default`, and above a sub-chain the operation already has. Below `switch`, Tab and `.` then offer only `case:` and `default`. |
| Shift-Enter (Alt-Enter) | edit the unit with a new line at its end: a `- ` value line (after the last one's `'''` text, if it has one), or for an operation whose own value is a `'''` text, a line of it. Only for operations that take several values; after a note, a new line instead. On a constant, a new constant after it. |
| d | delete it |
| # | comment it out: all its lines, and the sub-chain indented below it (which would otherwise belong to the operation above). The commented-out lines stay one unit, and `#` again puts them back. |
| m | move it: ↑↓ move it past other units, Tab and Shift-Tab change its level, Enter accepts, Esc puts it back. While moving, it shows as `[ line ]`. |
| c | copy it: like move, for a copy placed below it |
| Tab, Shift-Tab | indent it one level in or out, as far as the levels that fit there |
| z, Z | undo, redo |
| y, n | allow or refuse a command with effects in previews, when the preview asks |
| Ctrl-S, Ctrl-R | save; run the document for real in the terminal (Enter comes back), with the values for previews |
| v | in F4, on a constant: its value for previews and Ctrl-R, never saved (see above) |
| `:` | a command: `:w [file]`, `:load <file>`, `:effects ask\|on\|off`, `:value [name[=value]]`, `:run`, `:clear`, `:q`, `:q!` |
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
| Tab | complete what is typed (see below): an operation name, a ctx name, a shell word. A single candidate is inserted; several are listed after inserting what they share. With no text before the cursor, indent instead: on an operation line, the unit one level in, as far as one level below the operation above (`.` lists the operations there); in a `'''` text, the line. On an empty value line, Tab completes what the line can take, and indents only where there is nothing to complete. |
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
