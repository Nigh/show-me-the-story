[English](README.md) · [简体中文](README.zh.md)

<p align="center">
  <img src="docs/show-me-the-story.webp" alt="Show Me The Story" width="240">
</p>

# Show Me The Story

<p align="center"><a href="docs/guide.en.md">User guide</a> · <a href="https://github.com/Nigh/show-me-the-story/releases">Download releases</a></p>

A local application for writing long fiction with AI. One executable and a browser interface connect to an OpenAI-compatible model service to manage settings, plan batches of chapters, draft and revise prose, and export your work.

**The complete application ships as a single executable under 5 MB**—small enough to download, move, and keep anywhere.

You decide the story’s rules and direction. Those rules may be realistic or entirely fictional.

![Writing workspace](docs/screenshots/en/writing.webp)

![Batch outline planning](docs/screenshots/en/outline.webp)

New projects use a cache-friendly chapter-writing prompt. Existing projects saved with the previous built-in prompt are upgraded on load; customized prompts are preserved.

## First run

1. Download a release for your system, extract it into a directory you intend to keep, and launch it.
2. Open `http://localhost:48090` and create a Chinese or English project.
3. Open **API Settings** at the bottom of the sidebar and enter the API address, model identifier, and API key. Test the connection and save. You can do this before selecting a project; use the sidebar **Switch / new project** button to choose or create one afterward. Use the exact model identifier supplied by your provider.

The API model field accepts both dropdown suggestions and custom names. Use **Load models**, or test the connection successfully, to retrieve models from the configured endpoint; unavailable model lists do not prevent manual entry.
4. In **Story setup**, save the genre, title, target chapter length, style, and point of view. Manage characters, worldview, organizations, and relations together in **Story Details**.
5. In Outline, enter a synopsis and chapter count (1–36) for the first batch. Generate and review it. Suggestions show evidence and before/after changes; review and accept them individually or use **Accept all and save**. If the page offers Confirm outline, confirm before writing. Saved story details guide generation, and the batch is saved only after the setting check passes.
6. In Writing, generate one chapter, read and revise it, then accept it before continuing.

The top task bar shows the current phase and separate input and output token counts. Open **Task log** there for details.

In Writing, **Restart chapter** clears the writing-frontier chapter’s prose and summary while keeping its outline. Confirm the scope and back up first; chapter-only facts are removed, while author settings remain.

Start with a small batch and auto-confirm disabled to check the voice, characters, and model behavior.

The [first-story walkthrough](docs/guide.en.md#first-story) explains the input, expected result, and next step for each stage.

## Find the right workflow

| Goal | Guide |
|---|---|
| Connect a model and configure context/output limits | [Setup](docs/guide.en.md#setup) |
| Start a novel from an idea | [First story](docs/guide.en.md#first-story) |
| Add a story rule and correct the current chapter | [Knowledge and corrections](docs/guide.en.md#knowledge) |
| Edit a paragraph or revise a chapter | [Review and revision](docs/guide.en.md#revision) |
| Add chapters, replace an unwritten batch, plan an ending | [Batch planning](docs/guide.en.md#planning) |
| Understand facts, settings, and foreshadowing | [Consistency](docs/guide.en.md#consistency) |
| Import an existing work or create a sequel | [Import and continuation](docs/guide.en.md#import) |
| Proofread, export, and back up | [Completion](docs/guide.en.md#completion) · [Data](docs/guide.en.md#data) |
| Use skills and the assistant | [Skills and assistant](docs/guide.en.md#skills) |
| Resolve disabled buttons, failures, or incompatible projects | [Troubleshooting](docs/guide.en.md#troubleshooting) |

## Features

- Multiple projects; Chinese and English writing with independently switchable UI language. Browser and empty chat titles follow the UI language; cached status translations have [known limitations](docs/guide.en.md#setup).
- Batch outlines, long-term direction, ending intent, and planning reviews. Edit multiple unwritten chapter outlines and resolve reported conflicts before saving.
- Separate story setup and global API settings; one Story Details page for characters, worldview, organizations, relations, and story knowledge.
- Chapter drafting, review, paragraph editing, targeted revision, and optional auto-confirm.
- Extracted facts with source references, setting-change proposals, and foreshadow tracking.
- Save knowledge and revise a chapter: selected entries enter that request in full; later writing retrieves relevant entries.
- Existing-text import, optional writing/polishing skills, and a conversational assistant.
- Separate final proofreading, anchored reports, per-chapter proofreading undo, and continuation projects.
- Visible task phases, streaming output, logs, cancellation, local persistence, and text/outline/report exports. During generation, the preview stays on the latest seven paragraphs.

Consistency checks primarily use your story context; they are not online research. Authors still need to review model output.

## Running and storing data

The default data directory is the working directory at launch. You can pass an **existing directory**:

```bash
./show-me-the-story
./show-me-the-story /path/to/existing/novels
```

On Windows, double-click the executable or run:

```powershell
.\show-me-the-story.exe "D:\Novels"
```

Check the project directory printed at startup. An invalid directory argument falls back to the working directory. The default port is 48090; override it with the `PORT` environment variable.

Projects live in `storys/<project>/`. Stop tasks and close the program before copying the entire data directory for backup or migration. This release only opens v4 projects. Use the version recommended by the project list for older formats; do not edit the format number manually.

After tasks finish, use **Back up ZIP** in the project list to download a complete project. **Restore a project backup** restores it as a new project without overwriting the original. Select the restored project before asking the assistant about its entries; `search_project` searches stored characters, worldview, organisations, foreshadows, and outlines by keyword. Global API configuration and user Skills are excluded; preserve them separately when migrating. See [backups and restoration](docs/guide.en.md#data).

After an interrupted prose/progress save, reopening the project attempts to restore the last complete save. Damaged chapter files or failed recovery prevent the project from opening and display diagnostics. Preserve the entire project directory, including `progress.json.rollback` if present, then resolve file access problems or restore a backup. The rollback journal is not version history or a replacement for regular backups; do not run multiple writers against the same project.

Files are stored locally, but AI operations send relevant prose, settings, and prompts to your configured model service, which may charge for usage. API keys are stored in `api.json`; inspect shared files and logs for sensitive information. Use the application in a trusted local environment, not directly exposed to the public internet.

Release builds also write local diagnostics to `app.log` in the data directory shown at startup. Logs rotate at 5 MiB, retaining at most three files. Default logs contain task/request identifiers and error metadata, not prose or prompts. Inspect logs before sharing; see [diagnostic logging](docs/guide.en.md#diagnostics) for optional sensitive capture.

If Windows reports an unknown publisher, verify the download source. After deciding to trust the executable, use More info → Run anyway.

### Docker Compose

From the repository root, run `docker compose up -d` and open `http://localhost:48090`. Compose builds the image from source on the first run. After updating the source, run `docker compose up -d --build`.

Set deployment variables in a local `.env` file next to `compose.yaml`. For example, set `STORY_API_BASE_URL`, `STORY_API_MODEL`, and `STORY_API_KEY` to initialize API settings. Once `api.json` exists, settings are saved through the Web UI. Set `STORY_API_CONFIG_EDITABLE=false` to make them read-only. The Compose comments list all variables and mount examples. [compose.yaml](compose.yaml)

The `story-data` volume stores API settings, projects and custom Skills. For file-based migration, replace its mount with `./data:/data` before the first start, or use the separate project and Skill mounts in Compose. Create host directories writable by UID/GID `1000:1000`. Stop the service before copying data. Copy the contents of the volume or host data directory, any separately mounted folders, and the Compose settings and `.env` to the new checkout. Keep `api.json`, the project trees and the entire Skill library including `.registry.json` together with the deployment.

## Development

Go 1.25.1 with the standard library; Vite 5, Svelte 4, Tailwind CSS 4, DaisyUI 5, and `@xianii/design-system`. Frontend assets and built-in skills are embedded in the executable.

Install Go and Node.js, optionally [Task](https://taskfile.dev/):

```bash
task build
```

Or build manually:

```bash
cd frontend
npm install
npm run build
cd ..
go build -o show-me-the-story .
```

Use `task dev` for the backend and `task dev:frontend` for the frontend development server (5173, proxying API requests to 48090). Run `task screenshots` with Google Chrome installed to rebuild the README images from fixed offline sample data.

Checks:

```bash
go build ./...
go test ./...
go vet ./...
node frontend/src/lib/projectRestore.check.js
node frontend/src/lib/forceGraphLayout.check.js
```

See [AGENTS.md](AGENTS.md) for architecture and contribution constraints, and the [user guide](docs/guide.en.md) for workflows.

## License

[MIT](LICENSE)
