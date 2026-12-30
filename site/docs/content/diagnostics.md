# Diagnostics

[[toc]]

Every error of the compiler has a code: `KD` and four digits. This page says what each code means and what you can do about it.

```kuda no_check
pkg door

func area(width: i32, height: i32) -> i32 {
    return width * height
}

func door() -> i32 {
    return area(3, "4") // KD2015
}
```

```text
kuda: sema failed (1 errors)
door.kd:8:20: KD2015 at byte 123: type mismatch
```

The second line gives the file, line 8, column 20, the code and the reason. Here `"4"` is a text, and `area` wants a number.

The compiler explains each code itself:

```sh
kuda explain-error KD2015
```

```text
KD2015 [error] (type)
  cause: Type mismatch
  fix:   Change the expression type, fix the annotation, or perform an explicit cast (as T) when a conversion is intended.
```

`kuda explain-error --all` prints all codes, and `--json` prints them for a program. `kuda check --json` gives the place of each error in the same way.

## The first digit

| Code | About |
| --- | --- |
| `KD1` | Syntax |
| `KD2` | Names, types, layout and generics |
| `KD3` | Memory, errors, closures and promises about functions |
| `KD4` | Capabilities |
| `KD5` | Packages |
| `KD6` | Kuda Markup |
| `KD7` | Style and likely mistakes, from `kuda lint` |
| `KD8` | Limits on stack and steps |

The `KD7` codes come from `kuda lint` and are advice. Only `KD7004` also stops a build, when the `cap` block has an `impl`. All other codes on this page are errors, and an error stops the build.

## Syntax and names

| Code | What it means | What to do |
| --- | --- | --- |
| `KD1000` | Only in an editor: the file is too large for `kuda lsp` | Run `kuda check`, or split the file. |
| `KD1001` | The text at this place is not Kuda | Look at the line and the one before it. Often a bracket is missing. |
| `KD2001` | Two things have the same name | Rename one of them. |
| `KD2002` | This name is not known, or a type after `@repr` is not a whole number | Check the spelling, declare it or import its package. |
| `KD2004` | A struct has two fields, or an enum two variants, with the same name. Or a whole number does not fit its type, as in `let x: u8 = 300` | Rename one of them. Use a larger type or a smaller number. |
| `KD2005` | This type is not known | Check the spelling, declare it or import its package. |
| `KD2010` | `@target` names a target that does not exist | Use `native`, `gopkg`, `wasm32`, `ptx` or `all`. |
| `KD2050` | Nothing uses this import | Remove it. |

## Types and values

| Code | What it means | What to do |
| --- | --- | --- |
| `KD2003` | The value of an enum variant is not a constant whole number, or it does not fit the type of the enum | Write a number that fits. |
| `KD2006`, `KD2040` | The call has too many or too few arguments, or the data does not fit the variant of an enum | Compare it with the declaration of the function or the enum. |
| `KD2015` | A value has a different type from the one that is needed here | Change the value or the type, or convert with `as`. |
| `KD2016` | A function with a result can end without giving one | Add a `return` or a `fail` on every path. |
| `KD2017` | The program reads `.val` of an optional value that may be empty | Test `.has_val` first, or use `??`. |
| `KD2018` | A variable has no first value, and its type has no zero value | Give it a value. |
| `KD2020` | A condition is not a `bool` | Write a comparison, such as `n != 0`. |
| `KD2030` | The struct has no field with this name | Check the spelling. |
| `KD2301` | A `match` does not cover every case. An arm with a condition does not count | Add the missing arms, or `_ => ...`. |
| `KD2302` | A pattern names a variant that does not exist, or one of another enum. Or an arm is never taken, or its new name is taken already | Check the spelling and the type. Remove the arm, or choose another name. |
| `KD2401` | A floating-point number is too large or too small for its type, or a whole number needs more than 64 bits | Use a larger type or another number. |
| `KD2402` | A conversion could lose part of the value | Write it out with `as`. |
| `KD2902` | A constant expression overflows or divides by zero | Correct the expression. |
| `KD2415` | The program uses a part of the language that this compiler does not build yet | The message names the part. The program can be correct. Write it in another way. |

## Units

[Verification](/docs/verification) shows how to give a number a unit.

| Code | What it means | What to do |
| --- | --- | --- |
| `KD2101` | An operation mixes units, such as a time and a size | Use the same unit on both sides. |
| `KD2903` | Two values with `@unit` do not match | Convert one of them before you add or compare. |
| `KD2904` | A function such as `sin` gets a value with a unit | Divide by the unit first. |

## Layout

[Types and wire layout](/docs/types-and-wire) explains the attributes.

| Code | What it means | What to do |
| --- | --- | --- |
| `KD2201` | The fields do not add up to the size in `@wire` | Correct the size, or add a field for the space between. |
| `KD2202` | A size in `@wire` is not a whole number | Write a number. |
| `KD2203` | An enum holds a type that does not exist | Check the spelling, declare the type or import its package. |
| `KD2603` | `@derive` has an unknown or repeated name | Use each name once: [Generics and traits](/docs/generics-and-traits) lists them. |
| `KD2604` | Two fields get the same name in JSON or XML, or an attribute of a field is wrong | Correct the attribute. |
| `KD2605` | `@derive` cannot handle the type of a field | Use another type. A struct inside needs the same `@derive`. |
| `KD2905` | The widths of `@bits` do not fill the struct | Make them add up to the size in `@wire`. |
| `KD2907` | A type is larger than the target allows | Use a smaller size. |

## Vectors

[SIMD and math](/docs/simd-and-math) explains vectors.

| Code | What it means | What to do |
| --- | --- | --- |
| `KD2410` | This type and number of lanes do not make a vector | A vector has at most 64 bytes. |
| `KD2411` | Two vectors have different types or numbers of lanes | Make them the same. |
| `KD2412` | `shuffle` needs one constant index for each lane | Write the numbers out, inside the range. |
| `KD2413` | The operation does not exist for this kind of vector | Saturating arithmetic needs whole numbers. |
| `KD2414` | The value of `--simd` does not work for this build | Use `auto` or `scalar`. |

## Generics and traits

[Generics and traits](/docs/generics-and-traits) has working samples.

| Code | What it means | What to do |
| --- | --- | --- |
| `KD2501` | The number of type arguments is wrong | Give one for each parameter. |
| `KD2502` | The arguments give two different types for one parameter | Convert one of them. |
| `KD2503` | The compiler cannot find out a type parameter | Give the variable a type. |
| `KD2504` | A type contains itself, or a generic call never ends | Store an index in place of the value. |
| `KD2801` | An `impl` lacks a method of the trait | Add it. |
| `KD2802` | The type does not have the trait that is needed here | Write an `impl` for it, or import the module that has one. For `Eq` and `Ord`, use a type that has `==` or `<`. |
| `KD2803` | A type has one name twice, or more than one `impl` fits | Declare the name once, and keep one `impl`. |
| `KD2804` | Two `impl` blocks with `@specialize` are for the same type | Keep one. |
| `KD2805` | A method differs from the one in the trait | Copy the line from the trait: parameters, result and `uses`. |
| `KD2806` | A trait requires itself | Break the circle. |
| `KD2901` | A constant argument has the wrong type, or one is missing | Compare it with the declaration. |
| `KD2906` | A constant argument breaks the rule in `@requires` | Use a value that the rule allows. |

## Memory and borrows

[Memory and borrows](/docs/memory-and-borrows) explains the rules.

| Code | What it means | What to do |
| --- | --- | --- |
| `KD3001` | An enum holds a reference | Store the value itself or an index. |
| `KD3002` | A slice or a reference lives longer than its memory, or two that can write overlap | Let the caller give the memory, or use parts that do not overlap. |
| `KD3003` | A grant, or a file from `plan9.open`, is not closed on every path. The compiler does not look for files from `fs.open_ro` | Close it with `defer`. |
| `KD3004` | The program uses a handle after it was closed or given away | Close it once, at the end. |
| `KD3005` | One call gets two references to the same variable, and one can write, or the program writes to a fixed value | Pass different variables, or use `var`. |
| `KD3006` | `@budget` is wrong, or the function needs more than it allows | Use less, or raise the limit. |
| `KD3101` | A value of a `linear struct` is never used up | Give it to a function that takes it, on every path. |
| `KD3102` | The program uses a value after giving it away | Use it before, or pass a reference. |
| `KD3106` | A `drop` method allocates memory or can stop the program | Move that work into a method that you call yourself. |
| `KD3306` | A loop changes the list that it goes through | Change the list after the loop. |

## Errors

[Errors and recovery](/docs/errors-and-recovery) explains results with errors.

| Code | What it means | What to do |
| --- | --- | --- |
| `KD3201` | A `match` does not cover every error | Add the missing arms, or `_ => ...`. |
| `KD3202` | `?` passes on an error that the function does not declare | Add it after `!`, or handle it here. |
| `KD3203` | The program ignores a result that can be an error | Use `?` or `match`, or write `let _ = ...`. |
| `KD3205` | `errdefer` stands in a function that cannot fail | Use `defer`. |
| `KD3206` | Two arms handle the same error, or an arm can never run | Remove one. |
| `KD3207` | `.context()` needs a buffer for the trace | Add `@trace(trace)` and the parameter `trace: &mut ErrorTrace`. |
| `KD3208` | The text for `.context()` is not a fixed string | Write the text between quotes. |
| `KD3209` | `.context()` stands in a `@realtime` function | Leave it out there. |
| `KD3210` | The function does not declare this error, or its values are wrong | Add it after `!`, or correct the values. |
| `KD3211` | `.err` of a result with named errors is not a number | Compare it with 0, or use `match`. |

## Closures, tuples and iterators

[Closures and iterators](/docs/closures-and-iterators) says what builds today.

| Code | What it means | What to do |
| --- | --- | --- |
| `KD3301` | The parameter of a closure has no type | Write `\|x: i32\|`. |
| `KD3302` | A closure that names a local variable leaves the function that made it | Pass it down as `&func(T) -> R`. Or name no local variable, and store it as `func(T) -> R`. |
| `KD3303` | A closure captures a linear value or a channel | Pass it as an argument. |
| `KD3304` | The names and the parts of a tuple do not match | Write one different name for each part. |
| `KD3305` | A step of an iterator chain has the wrong arguments, or the chain is used twice | Correct the step, or begin a new chain. |
| `KD3401` | The compiler cannot join the steps of a `@prove_fused` function into one loop | Use one chain, or remove the attribute. |

## Tasks and channels

[Concurrency](/docs/concurrency) has samples.

| Code | What it means | What to do |
| --- | --- | --- |
| `KD3007` | A branch of `par` writes a variable that another branch uses | Give each branch its own, or use `atomic`. |
| `KD3105` | An arm of `alt` changes a variable outside without a way back | Change it after the `alt`. |

## State machines

[Verification](/docs/verification) explains `@fsm`.

| Code | What it means | What to do |
| --- | --- | --- |
| `KD2701` | The enum has no `@fsm`, or its description is wrong | Name the first state and write each `@transition`. |
| `KD2702` | A state can never be reached | Add a transition to it, or remove it. |
| `KD2703` | A state has no way out and is not marked as an end | Add a transition, or name it in `terminal`. |
| `KD3103` | This step from one state to the next is not allowed | Follow the transitions of the enum. |
| `KD3104` | A value is dropped before it reached an end | Bring it to an end first. |

## Promises about a function

These codes say that a function does not keep what its attribute promises. [Verification](/docs/verification) explains the attributes.

| Code | What it means | What to do |
| --- | --- | --- |
| `KD2041` | A `@deterministic` function calls one with `@fastmath` | Call another function. |
| `KD2505` | A `@prove_elided` function still needs a check while it runs | Test the range first, with `if` or `guard`. |
| `KD2601` | `@requires` or `@ensures` is not a condition about the parameters | Correct it. Put a longer condition in quotes. |
| `KD2602` | A `@grad` function does not return a floating-point number, or has `uses` | Keep it a plain computation. |
| `KD3204` | A `@no_panic` function can stop the program | Check the values first, or return an error. |
| `KD3402` | Counting or profiling does not work with this code or these flags | Use one at a time, and not with `@realtime`. |
| `KD3403` | An `@assert_fact` about the machine code is false | The message shows the real number. |
| `KD3404` | An `@assert_fact` is not written correctly | Write a comparison, such as `frame_bytes <= 64`. |
| `KD3405` | A `@realtime` function does something that it promised not to | The message names the call. |
| `KD3406` | `@realtime` has an argument that the compiler does not know | Use `max_stack` and `alloc`. |
| `KD4401` | A `@constant_time` function depends on a secret value | Compute without `if`, indexes or division on the secret. |
| `KD8003` | The stack is larger than `@budget` allows, or has no limit because of recursion, or a `@no_panic` function can stop | Use less stack, or a loop in place of recursion. |
| `KD8005` | The compiler cannot show that `@budget(steps = N)` holds | Give each loop a fixed limit, or raise `N`. |

## Capabilities

[Capabilities](/docs/capabilities) explains `uses`. The line of `main` must name everything that the program touches, also in its libraries, and the compiler checks all of it. In the line of another function, a missing entry can stay without a message.

| Code | What it means | What to do |
| --- | --- | --- |
| `KD4200` | This word is not a mode | Use `ro`, `wo`, `rw`, `stat`, `ctl`, `exec` or `none`. |
| `KD4201` | The `uses` line of `main` does not name everything that the program does. Or another function with a `uses` line does more than the line says | Add the path and mode, or remove the call. |
| `KD4202` | The program needs a capability that `kuda.toml` does not allow | Add it to `allow` after a look at the code that needs it. |
| `KD4301` | A raw pointer needs `/unsafe/raw` | Use a slice or a reference, or declare it. |
| `KD4302` | A call of a C function needs `/unsafe/ffi:ctl` | Declare it in one small function. |
| `KD4303` | Direct access to a device needs `/unsafe/mmio` | Declare it in one small function. |
| `KD4304` | Assembly needs `/unsafe/asm:ctl` | Declare it in one small function. |
| `KD4305` | A module asks for more than the lock file recorded, or more than its `caps` in `kuda.toml` allow | Read what changed before you accept it. |
| `KD4306` | A module asks for an unsafe capability that nobody allowed | Read its code before you accept it. |

## Grants

A grant is a value that gives a function access to one entry of a `cap` block. [Capabilities](/docs/capabilities) shows one.

| Code | What it means | What to do |
| --- | --- | --- |
| `KD4210` | A `capability` has an unknown verb or a wrong method | Use `open`, `walk`, `read`, `write`, `ctl`, `stat`, `watch` or `clunk`. |
| `KD4211` | `@entry` does not name an entry of the `cap` block | Use the name of an entry with a mode that allows it. |
| `KD4212` | A grant would give more rights than the one it came from | Ask for the same or less. |
| `KD4213` | The `cap` block has no `impl` for this capability | Write `@entry(...) impl Name for Block {}`. |
| `KD4214` | The program uses a grant after `revoke` | Only `clunk` is allowed then. |
| `KD4215` | The path of a grant leaves its folder | Use a path below it, without `..`. |

## Packages

[Commands and editors](/docs/tooling) explains `kuda.toml`, the lock file and `kuda get`.

| Code | What it means | What to do |
| --- | --- | --- |
| `KD5000` | The compiler cannot read a file, or the folder has no Kuda files | Check the path. |
| `KD5001` | Packages import each other in a circle | Move the shared part into a third package. |
| `KD5002` | The import does not exist here | Check the spelling. `x.browser` needs `--target=browser`. |
| `KD5003` | The compiler does not find the package, or the path starts with `./`. Also a page of `@mdpp_file` that is missing or outside the folder of its `.kd` file | Write the path from the name of the module, such as `app.storage`. Put the page into the folder of the `.kd` file or below it. |
| `KD5004` | The package is inside an `internal` folder of somebody else | Use the public part of the module. |
| `KD5005` | Files in one folder have different `pkg` names. The message lists them | Give them the same name, or move one package to a folder of its own. |
| `KD5010` | A file differs from the lock file | Undo the change, or write the lock again. |
| `KD5011` | Two packages or two imports have the same name | Rename one with `as`. |
| `KD5012` | A project has more packages or settings than the compiler can hold | Split it. |
| `KD5014` | The module is not in the cache, or its `kuda.toml` gives another name or version | Run `kuda get`. For a copy on your disk, correct its `kuda.toml`. |
| `KD5015` | `kuda audit`: a version is neither a version tag nor a commit, so its content can change | Name a tag or a commit. |

`kuda explain-error` does not know `KD2603`, `KD2604`, `KD2605` and `KD5015`.

## Kuda Markup

[Web servers and pages](/docs/web-and-kdm) shows a `.kdm` file. The compiler reports these codes at the line of that file.

| Code | What it means | What to do |
| --- | --- | --- |
| `KD6000` | The markup is not complete, such as a tag without its end, or two components have the same name | Close the tag, or rename one component. |
| `KD6001` | An attribute such as `onclick="..."` holds JavaScript | Write `@click={name}` in a component with `@island`. |
| `KD6002` | A tag such as `<script>` can run foreign code | Remove it. |
| `KD6003` | A link begins with `javascript:` or another scheme that is not safe | Use `https:`, `mailto:` or a path. |
| `KD6005` | A `<style>` block or a `style` attribute has `@import` or another part that is not safe, or its CSS is not complete | Remove that part, or close the bracket or the text. |
| `KD6006` | A component handles events without `@island`, or an `@island` does not name the part of the page that it changes | Add `@island` and a line such as `uses /dom/counter:rw`. |
| `KD6007` | Values with `derived` need each other in a circle | Break the circle. |
| `KD6009` | An `import` in the file cannot be used | Check the path and the name of the function. |
| `KD6010` | A component gets a value that it does not know, lacks one that it needs, or gets text in place of a number | Compare it with the line that declares the component. |

## Lint warnings

`KD7001` to `KD7018` come from `kuda lint`. [Commands and editors](/docs/tooling) lists what it looks for.

## Codes that you will not see

`kuda explain-error` knows these codes too, but this compiler does not report them:

| Code | About |
| --- | --- |
| `KD1002`, `KD1003` | Missing word, unknown unit. Mistakes of this kind are `KD1001`. |
| `KD6004`, `KD6008` | Kuda Markup: advice on access for all readers, and proofs about a component |
| `KD7002`, `KD7012` to `KD7014` | Lint rules. An import that nothing uses is the error `KD2050`. |
| `KD8001`, `KD8002` | Undefined behavior and pointer rules, from an interpreter that is gone |
| `KD8004`, `KD8101` to `KD8108` | Simulated runs and tasks that can continue after a crash |
| `KD8006`, `KD9000` | Checks of the optimizer and messages of another code generator |
| `KD8201` to `KD8212` | Messages of the older test runner. `kuda test` reports in plain words. |
| `KD8213`, `KD8214` | Messages for editors |
