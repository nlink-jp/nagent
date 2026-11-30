# Attachments: @-references

`@<path>` attaches a file or directory to your message. The reference
is parsed from what **you** type — never from model output or tool
results — which is what makes the out-of-project exceptions below safe.
Tab completes the path; anything that cannot be attached is reported
rather than silently dropped — to you, and to the model as
`[not attached: <path>]` with the reason quoted as data (an error's text
can quote the file), so it never answers as if it had read a file it was
not given (design B-agent-18) — and attached content
reaches the model isolated as untrusted data, exactly like tool output.

## Files and directories

`@src/main.go これ直して` sends the file with the instruction;
`@docs/` sends a directory listing. References resolve inside the
project only, symlinks included.

## Images (gem-agent ADR-0012)

Screenshots are first-class input. Three ways in, plus one for the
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

Two paths per gem-agent ADR-0012's split: `@report.pdf` / `@data.xlsx` when you
choose the file (absolute and ~ paths allowed — you typed them), the
`read_document` tool when the model does (project-confined). Legacy
.doc/.xls/.ppt are out of scope, stated loudly. PDFs cap at 12MB
(a clipped PDF is a broken file), Office files at 32MB compressed with
a bounded extraction budget.

## Audio and video (gem-agent ADR-0027)

Attach recordings and clips with `@memo.m4a` / `@clip.mp4` (in-project,
absolute, or ~ paths) — the model transcribes and understands them
natively.

With `[backend.<name>].bucket` set, media ALWAYS routes through your GCS bucket as
a `gs://` URI (content-addressed, deduplicated, verified against the
hash during upload, never deleted by nagent — set a bucket lifecycle
rule): inline bytes would be re-sent with every round's history replay,
while a URI is a few dozen bytes. Without a bucket, media attaches
inline up to 15MB and larger files are refused naming both remedies.
Uploads run under the turn's context, so Ctrl+C reaches them.

Verified live: an inline voice memo transcribed exactly, and a
bucket-routed video answered from both its audio track and its frames.

**The roles.** The upload checks whether the object exists
(`storage.objects.get`) and then writes it (`storage.objects.create`); it
never deletes or overwrites. On the bucket, `roles/storage.objectCreator`
and `roles/storage.objectViewer` give exactly these. On the project, the
identity also needs `roles/serviceusage.serviceUsageConsumer`: the storage
client names the configured project as the quota project, and without the
role the upload is refused with `serviceusage.services.use`. Vertex reads
the `gs://` object with its own service agent, not with the caller's
credentials: a caller with no access to the bucket still had its object
read. For a bucket in the same project that needs nothing more. Measured on
2026-11-30 with a service account that held `roles/aiplatform.user` and
these three and nothing else, removing each in turn: without
`objectViewer` the existence check is refused, without `objectCreator` the
write is. A bucket in another project was not measured.

One retention consequence: a transcript that references a `gs://`
object replays it on every turn. If your lifecycle rule deletes the
object, the turn error says so and names the way out (`/clear`, or
`/compact` past the attachment).
