# Markdown and documentation

[[toc]]

Write a comment above a function, and `kuda doc` turns it into a page of your manual. The comment and the page are Markdown, so you can use lists, links and code in both.

```kuda
// Package shapes measures simple shapes.
pkg shapes

// Circle is a circle around the origin.
struct Circle {
    Radius: f64,
}

// Area returns the area of the circle.
func (c: &Circle) Area() -> f64 {
    return 3.141592653589793 * c.Radius * c.Radius
}

// Grow makes the circle larger by the factor `k`.
//
// A factor below 1 makes it smaller.
func Grow(c: &mut Circle, k: f64) {
    c.Radius *= k
}
```

```sh
kuda doc shapes.kd > shapes.md
```

The file `shapes.md` then holds this:

````markdown
# `shapes`

## `struct` `Circle`
- Signature: `struct Circle`

Circle is a circle around the origin.

## `func` `Area`
- Signature: `func (c: &Circle) Area() -> f64`

Area returns the area of the circle.

## `func` `Grow`
- Signature: `func Grow(c: &mut Circle, k: f64)`

Grow makes the circle larger by the factor `k`.

A factor below 1 makes it smaller.
````

## What the page shows

| In your source | On the page |
| --- | --- |
| A function, method, struct, enum or trait whose name starts with a capital letter | An entry with its signature |
| The comment directly above it, with `//` or `///` | The text of the entry |
| A `uses` row | A line `Uses:` with the capabilities |
| An attribute, such as `@must_use` | A line `Attributes:` |
| A name that starts with a small letter | Nothing |
| A constant, a field, or the comment above `pkg` | Nothing |

An empty line between the comment and the function separates them. Use that for remarks that only the readers of the source need.

Start the comment with the name of the thing, and say what a caller gets. Name the errors and the limits that a caller must know.

## Document a whole package

`kuda doc` reads one file at a time. In a shell, a loop puts the files of a package on one page:

```sh
for file in *.kd; do kuda doc "$file"; done > API.md
```

For a tool that wants data instead of a page, `--json` prints the same entries:

```sh
kuda doc --json shapes.kd
```

Each entry has `kind`, `name`, `signature`, `uses`, `doc` and `attrs`.

## Read the reference in the terminal

| Command | What it prints |
| --- | --- |
| `kuda help build` | The usage and the options of a command |
| `kuda idioms` | The style guide |
| `kuda idioms guard` | The sections of the style guide that match a word |
| `kuda api` | The list of reference topics |
| `kuda api guard` | The lines of the reference that match a word |
| `kuda explain-error KD4201` | What an error code means and how to fix it |

None of them needs the network. `kuda api`, `kuda idioms` and `kuda explain-error` also take `--json`.

:::note
The topics of `kuda api` are short summaries. For the options of a command, `kuda help` is right.
:::

## Put a page into a program

A web server can carry its pages inside the program file. Turn the Markdown into HTML with a tool that you like, and embed the result:

```kuda
// Check and build this with --embed about=about.html.
pkg site

const About: []u8 = @embed_bytes("about")

func Page() -> []u8 {
    return About
}
```

```sh
kuda build --embed about=about.html -o site .
```

`--embed` gives the file `about.html` the name `about`, and `@embed_bytes("about")` is the content of that file as bytes. `kuda check`, `kuda run` and `kuda verify` take the same option. [Web servers and pages](/docs/web-and-kdm) shows how to send such a page.

:::warning
A Markdown tool may pass HTML in the source through to the page. If other people can edit the source, turn that off in the tool.
:::

The Go-based compiler had a Markdown renderer of its own, with the command `kuda md` and the expressions `@mdpp` and `@mdpp_file`. This compiler has no such command, and it stops at the two expressions with `KD2415`.

## The Markdown of this manual

The chapters that you read here are Markdown files in the folder [`site/docs/content`](https://github.com/odvcencio/kuda/tree/main/site/docs/content). They use the common forms and two more:

- `[[toc]]` becomes the table of contents.
- `:::note`, `:::tip` and `:::warning` start a colored box, and `:::` ends it.

```markdown
:::note
A box like this one.
:::
```

A sample starts with three backticks and the name of the language. The word `no_check` after `kuda` marks a sample that is not meant to pass the checks of the package compiler.
