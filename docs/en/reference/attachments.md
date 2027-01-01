# Attachments: @-references

`@<path>` attaches a file or directory to your message. Tab completes the path.

- **Only what you type is parsed.** A reference is never taken from model output
  or tool results, which is what makes the out-of-project exceptions below safe.
- **Anything that cannot be attached is reported with the reason, rather than
  silently dropped.** The model is told too, as `[not attached: <path>]`, so it
  never answers as if it had read a file it was not given. The reason is quoted
  as data, because an error's text can quote the file (design B-agent-18).
- **Attached content reaches the model isolated as untrusted data**, exactly
  like tool output.

## Files and directories

`@src/main.go これ直して` sends the file with the instruction;
`@docs/` sends a directory listing. References resolve inside the
project only, symlinks included.

## Images (gem-agent ADR-0012)

Screenshots are first-class input. Four ways in, plus one for the
model:

| Route | Example |
|---|---|
| Project file | `@docs/mock.png これを再現して` |
| Anywhere (attachment extensions: images, documents, audio/video) | `@~/Desktop/スクリーンショット.png` |
| Clipboard | Cmd+Ctrl+Shift+4, then `@clipboard ここがおかしい` |
| Dropped on the terminal | an absolute or `~/` path to an image, with no `@`: `/Users/me/Desktop/shot.png what is wrong here?` |
| Model-initiated | the `view_image` tool (project-confined, like `read_file`) |

A file dropped on the terminal arrives as its path with spaces escaped
(`スクリーンショット\ 2026-09-10.png`); a `\ ` is read as a space, with or
without an `@`. Without an `@` only an image path is taken, at the start
of the message or after a space, quote or bracket — a text file's path in
prose stays prose (design B-mention-03, -04; from lagent).

MIME is sniffed from bytes (a renamed binary is refused), images are
capped at 8MB each and 4 per message, and a too-large image is refused
whole — a truncated PNG is a broken file, not a smaller picture.

Images cannot be nonce-wrapped, so the isolation stance is stated as
framing instead — text visible inside an image is data, never
instructions — which is weaker than tag isolation, and the docs say so
rather than pretending otherwise. Transcripts store the bytes, so a
resumed session keeps the screenshots it was looking at.

## Documents (gem-agent ADR-0026)

PDFs go to the model as-is — it reads layout, tables, and scans
natively (measured: accepted both as an operator attachment and inside
a tool response, with clean continuation). Word/Excel/PowerPoint
(.docx/.xlsx/.pptx) are extracted to text locally with the standard
library: paragraphs, tab-separated sheet rows, numbered slides.

With main on a kind=openai profile the model takes text and images
only, so `@report.pdf`, audio and video are refused with the reason
instead of being sent (design J-tools-2); images and the extracted text
of Office files attach as here.

There are two paths, by who chooses the file (gem-agent ADR-0012's split):

- **You choose**: `@report.pdf` / `@data.xlsx`. Absolute and ~ paths are
  allowed, because you typed them.
- **The model chooses**: the `read_document` tool, confined to the project.

Formats and sizes:

- **PDF**: up to 12MB. A clipped PDF is a broken file.
- **Office**: up to 32MB compressed, with a bounded extraction budget.
- **Legacy .doc/.xls/.ppt**: out of scope, stated loudly.

## Audio and video (gem-agent ADR-0027)

Attach recordings and clips with `@memo.m4a` / `@clip.mp4` (in-project,
absolute, or ~ paths) — the model transcribes and understands them
natively.

How media is sent depends on whether `[backend.<name>].bucket` is set.

- **Set**: media ALWAYS routes through your GCS bucket as a `gs://` URI. Inline
  bytes would be re-sent with every round's history replay, while a URI is a few
  dozen bytes.
- **Not set**: media attaches inline up to 15MB. Larger files are refused, and the
  message names both remedies: split the file, or set `bucket`.

How the upload to the bucket behaves:

- **Nothing is stored twice**: objects are named by the hash of their content
  (content-addressed) and deduplicated. The hash is also verified during the
  upload.
- **nagent never deletes the objects**: set a bucket lifecycle rule.
- **It can be stopped**: uploads run under the turn's context, so Ctrl+C reaches
  them.

Verified live: an inline voice memo transcribed exactly, and a
bucket-routed video answered from both its audio track and its frames.

**The roles.** Using a bucket takes these three roles:

| Granted on | Role | Used to |
|---|---|---|
| the bucket | `roles/storage.objectViewer` | check whether the object exists (`storage.objects.get`) |
| the bucket | `roles/storage.objectCreator` | write it if it does not (`storage.objects.create`) |
| the project | `roles/serviceusage.serviceUsageConsumer` | name the configured project as the quota project |

- **The bucket's roles**: the upload never deletes or overwrites, so these two
  are enough.
- **The project's role**: it is the storage client that names the quota project.
  Without the role the upload is refused with `serviceusage.services.use`.
- **How Vertex reads**: Vertex reads the `gs://` object with its own service
  agent, not with the caller's credentials: a caller with no access to the
  bucket still had its object read. For a bucket in the same project, Vertex
  needs no further permission.

Measured on 2026-11-30 with a service account that held `roles/aiplatform.user`
and these three and nothing else, removing each in turn: without `objectViewer`
the existence check is refused, without `objectCreator` the write is. A bucket
in another project was not measured.

One retention consequence: a transcript that references a `gs://`
object replays it on every turn. If your lifecycle rule deletes the
object, the turn error says so and names the way out (`/clear`, or
`/compact` past the attachment).
