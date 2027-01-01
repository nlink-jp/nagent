# Moving from v0.11 to v0.12

v0.12 changed where the model settings are kept. With a `config.toml` written
for v0.11 or earlier, v0.12 does not start. This document is written so that
someone running v0.11 can follow it from the top and be done.

- `nagent migrate` moves the settings. Before it writes, it checks that every
  use resolves to the same model and destination as before.
- The file as it was is kept as `config.toml.before-migrate`.
- Session records, memory, the approval settings, the MCP server definitions,
  skills, the runbook set and the ledger do not change. The fingerprints of
  confirmed runbooks do not change either.

Coming from a version before v0.11, check the changes of the versions in
between in the [CHANGELOG](../../CHANGELOG.md) too.

## 1. What changed

| Up to v0.11 | v0.12 | What you do |
|---|---|---|
| The model settings (the `[backend.<name>]`, `[model.<use>]` and `[models.<set>.<use>]` tables) are written in `config.toml` | They are written in a model settings file beside it, `models/<name>.toml`. `config.toml` names that file with `set` in its `[model]` table | Move them with `nagent migrate` ([chapter 3](#3-the-steps)) |
| `--model` changes the model for one start | The flag is gone. A start with it stops | Change the model settings file ([4.1](#41-changing-the-model)) |
| Eight environment variables, `NAGENT_MODEL` among them, give model settings | Not read. While one of them is set, every command stops | Write the value in a file and unset the variable ([4.2](#42-values-you-gave-in-the-environment)) |
| `GOOGLE_CLOUD_PROJECT` and `GOOGLE_CLOUD_LOCATION` give the project and the location | Not read (nothing stops when they are set) | Write `project` and `location` in the file ([4.2](#42-values-you-gave-in-the-environment)) |
| The Cloud Logging project follows from the model profiles | It is written as `project` in `[telemetry.cloud_logging]`. Enabled without it, the start stops | `nagent migrate` adds it |
| A flag given an empty value (`-p ""`, for one) is read as no flag | It stops | Correct your scripts ([4.4](#44-flags-given-an-empty-value)) |

## 2. What to check before you start

Check these four things. The commands print names only, never a value.

**How many configuration files you have.** If you keep several and pick one
with `--config`, each is moved.

**Whether a model setting is in the environment.**

```sh
env | grep -o '^NAGENT_[A-Z_]*'
grep -o 'NAGENT_[A-Z_]*' ~/.zshrc
```

If one of the eight in the table of [4.2](#42-values-you-gave-in-the-environment)
is printed, it is one to clear away. Look the same way in any other shell
configuration file you use. A variable that is not in the table
(`NAGENT_STATE_DIR`, for one) stays as it is.

**Whether anything uses `--model`.** Look in shell aliases, scripts and the
settings of other tools.

**Whether the worker is installed.**

```sh
nagent worker status
```

`worker: not registered` means it is not.

When you have checked them, **update first, then move.** `nagent migrate` is a
command of v0.12. v0.11 does not start on the settings as moved, and v0.12 does
not start on the settings as they were. So from the update until the move is
done, nagent does not start.

With the worker installed, the worker starts nothing in that time either.

- Approved tasks wait in the ledger, and no attempt is spent.
- Runbooks that run by the clock do not run in that time either.

## 3. The steps

### 3.1 Update

```sh
brew upgrade nlink-jp/tap/nagent
nagent --version
```

When it says `nagent version v0.12.0`, or a later version, go on.

### 3.2 Clear the environment variables

Unset the eight variables you found in chapter 2, and take them out of your
shell configuration file. While one is set, every command stops, and
`nagent migrate` is one of them.

A value you gave in a variable goes in a file. Write it first in the same table
of your `config.toml` as it is now (the value of `NAGENT_PROJECT`, for one, is
`project` in `[backend.<name>]`). The `nagent migrate` that follows then moves
it to the model settings file with the other lines. If you leave one out,
`nagent migrate` writes nothing and names what is missing.

### 3.3 See what will be written

```sh
nagent migrate --dry-run
```

It writes nothing and lists what it would write. For the example `config.toml`
of v0.11 it prints this.

```text
nagent migrate: ~/.config/nagent/config.toml

  write   ~/.config/nagent/models/gemini.toml
            the model settings file config.toml names
            [backend.gemini] [model.main] [model.risk] [model.summary] [model.librarian]
  copy    ~/.config/nagent/config.toml.before-migrate
            config.toml as it is now
  rewrite ~/.config/nagent/config.toml
            adds     [model] set = "gemini"
            removes  [backend.gemini] (line 15)
            removes  [model.main] (line 102)
            removes  [model.risk] (line 135)
            removes  [model.summary] (line 149)
            removes  [model.librarian] (line 155)
            every other line stays as it is

Checked: the new files load, and each use resolves to the same backend, model, thinking level and context window as config.toml gives it now. Approved runbook entries keep their fingerprints.

dry run: nothing was written
```

It reads as follows.

| Line | What it means |
|---|---|
| `write` | A model settings file to be made. Its name is the name of the profile main runs on |
| `copy` | The copy of the file as it is |
| `rewrite` | The `config.toml` to be rewritten, with the lines added and the tables removed. Every other line stays |
| `keep` | A file that is already there with exactly the text to be written, and is left as it is |
| `Checked:` | The report that the new files load and that every use resolves to the same destination as before |

When there is no `Checked:` line and it stops with a reason, nothing was
written. Correct what the reason names and type it again
([chapter 5](#5-what-is-said-and-what-to-do)).

### 3.4 Move

```sh
nagent migrate
```

It prints the same list, asks, and then writes. `done: N file(s) written` at
the end means it is done. Without a terminal it writes only with `--yes`.

### 3.5 Move your other configuration files

If you keep several and pick one with `--config`, move them one at a time.

```sh
nagent migrate --dry-run --config <path>
nagent migrate --config <path>
```

A model settings file is made in `models/` beside that configuration file. Its
name is the name of the profile main runs on. When two configuration files give
the same name and the text differs, `nagent migrate` stops instead of replacing
the file. Give another name with `--set <name>` then.

### 3.6 Start and check

```sh
nagent
```

The startup display has a `model settings <name> (<path>)` line, with a `uses`
line for each use below it. When the `uses` lines are the same as under v0.11,
the models and the destinations have not changed.

### 3.7 Have the worker read it again

Only with the worker installed.

```sh
nagent worker reload
nagent worker status
```

On `reload` the worker starts again by itself, on the settings as moved. When
work is running, it waits for it to end. While the first line of `status` is
`worker: starting`, type it again a few seconds later. It is done when these
three hold.

- The first line is `worker: running`
- `version:` is v0.12.0, or a later version
- No `notice:` line says `the configuration does not load`

A worker run by hand with `nagent worker run` does not start again by itself.
Stop it and run it again.

## 4. What replaces what you did before

### 4.1 Changing the model

There is no `--model`. To change the model, change the model settings file.
There are two ways.

**Change the model you always use.** Rewrite `set` in `config.toml` to the name
of another model settings file.

```toml
[model]
set = "local"
```

**Pick one at each start.** Keep two configuration files, each naming another
model settings file, and pick with `--config`.

```text
~/.config/nagent/
  config.toml          [model] set = "gemini"
  local.toml           [model] set = "local"
  models/gemini.toml
  models/local.toml
```

```sh
nagent                                       # on the models of gemini
nagent --config ~/.config/nagent/local.toml  # on the models of local
```

Each configuration file can differ in the settings that are not about models
too, such as the MCP preload and the audit log. The examples of a model
settings file are in `examples/models/` of the repository.

The one thing that changes per start is main's thinking level (`--thinking`).

### 4.2 Values you gave in the environment

| Environment variable no longer read | The key to write instead (model settings file) |
|---|---|
| `NAGENT_MODEL` | `name` in `[model.main]` |
| `NAGENT_PROJECT` | `project` in `[backend.<name>]` |
| `NAGENT_LOCATION` | `location` in `[backend.<name>]` |
| `NAGENT_PROVIDER` | `provider` in `[backend.<name>]` |
| `NAGENT_BASE_URL` | `base_url` in `[backend.<name>]` |
| `NAGENT_API_KEY` | `api_key_file` in `[backend.<name>]` (naming a file of mode 0600 that holds the key) |
| `NAGENT_LLM_TRACE` | `trace` in `[backend.<name>]` |
| `NAGENT_REASONING_EFFORT` | `thinking` in `[model.main]` |

- While one of these eight is set, every command stops (`--help`, `--version`,
  `nagent help` and shell completion still answer). It stops so that nagent
  does not run, without a word, on another model or destination than the
  variable names.
- `GOOGLE_CLOUD_PROJECT` and `GOOGLE_CLOUD_LOCATION` are used by other tools
  too, so nothing stops when they are set. nagent does not read them: the
  project and the location are the `project` and `location` written in the
  profile. If you ran on the values of those variables, check the model
  settings file after the move.
- With `GOOGLE_VERTEX_BASE_URL` set, nagent stops where it connects to a
  `vertex` profile. Unset it.
- A key is not kept in a variable: put it in a file of mode 0600 under
  `~/.config/nagent/keys/` and name it with `api_key_file`.

### 4.3 The model_set of runbooks and perspectives

A runbook's `model_set` goes on working under the name it has.
`nagent migrate` moves each `[models.<set>.<use>]` set to `models/<set>.toml`.
A runbook with no `model_set`, or with `default`, runs on the models of the
file that `set` in `config.toml` names.

The move does not change a fingerprint, so nothing has to be confirmed or
approved again.

### 4.4 Flags given an empty value

A flag that takes a value stops when the value is empty. Up to v0.11 it was
read as no flag: `-p "$PROMPT"`, for one, started an interactive session when
the variable was empty.

In a script that passes a variable that can be empty to a flag, leave the
whole flag out when it is empty.

```sh
nagent ${ALLOW:+--allow} ${ALLOW:+"$ALLOW"} -p "$PROMPT"
```

This form works in sh, bash and zsh alike. A value that is always needed, as
for `-p`, is checked in the script before it is passed.

## 5. What is said, and what to do

| What is said (how it begins) | What it means | What to do |
|---|---|---|
| Begins with `unknown key(s) in …config.toml: backend, …` and ends by pointing at `nagent migrate` | `config.toml` has the shape of v0.11 or earlier | `nagent migrate` ([chapter 3](#3-the-steps)) |
| `nagent no longer reads model settings from the environment, …` | One of the eight variables is set. The text names the variables and the keys to write | Write them in the file and unset ([4.2](#42-values-you-gave-in-the-environment)) |
| `--model is no longer a flag: …` | The start had `--model` | Drop the flag and change the model settings file ([4.1](#41-changing-the-model)) |
| `-p was given an empty prompt: …` (the same form for the other flags) | The flag's value is empty | Correct the script ([4.4](#44-flags-given-an-empty-value)) |
| `[telemetry.cloud_logging] is enabled and names no project …` | Cloud Logging is enabled and no project is written | Write `project` in `[telemetry.cloud_logging]` |
| `nothing to move: …` | That configuration file was already moved | Nothing |
| `nagent migrate` gives a reason and stops without writing | One of: the new files would not resolve a use to the same destination as before; a file with other text is already there; the settings are written in a way that cannot be moved as text | Correct what the reason names and type it again. For a way of writing that cannot be moved, move it by hand ([2.8 of the manual](manual.md#28-moving-a-configuration-file-from-v011-or-earlier)) |
| `notice: the configuration does not load, …` in `nagent worker status` | The worker started on the settings as they were before the move | `nagent worker reload` after `nagent migrate` |
| `worker: starting` in `nagent worker status` | The worker has just started | Type it again a few seconds later |

## 6. Going back

To put the settings back as they were before the move, give the copy its
name back.

```sh
cp ~/.config/nagent/config.toml.before-migrate ~/.config/nagent/config.toml
```

What starts on settings of this shape is nagent up to v0.11. v0.12 does not
start, and points at `nagent migrate`. The files made in `models/` are not read
by v0.11, so leaving them changes nothing.

v0.11.0 itself is on [its release page](https://github.com/nlink-jp/nagent/releases/tag/v0.11.0).

## 7. More

- [2.8 of the manual](manual.md#28-moving-a-configuration-file-from-v011-or-earlier) — what
  `nagent migrate` writes, and the steps for moving a file by hand
- [2.4 of the manual](manual.md#24-create-the-configuration-file) — the shape of the two files
- [15.11 of the manual](manual.md#1511-model-settings-are-not-read-from-the-environment) — the
  environment variables no longer read
- [18.11 of the manual](manual.md#1811-after-upgrading-nagent) — updating on a machine with
  the worker installed
- [The configuration reference](reference/configuration.md) — every key
- [CHANGELOG](../../CHANGELOG.md) — the list of changes in v0.12.0
