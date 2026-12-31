# Greenbar: open source OpenCode alternative in Go

**Your code, line by line, and your yes before it changes.** Greenbar is a coding agent for the terminal, together with a self-hosted server for the team. A language model looks through the project, proposes edits and commands, and you see each one before it happens. The server holds the models, the rules, shared commands and the talks worth keeping.

![A proposed edit in the terminal, waiting for a yes](docs/screenshots/terminal-edit.jpg)

*A picture of the real screen output of the program, with a stand-in model.*

## What it does

- **Talk about the code in the terminal.** The model can list, search, read and outline files. Name a file yourself with `@`.
- **See each edit as a coloured difference** and answer yes, always in this talk, no, or no with a reason. The model hears the reason.
- **Go back.** `/undo` and `/redo` work for changed, new and deleted files. If somebody else changed the file meanwhile, Greenbar says so and leaves it alone.
- **Plan or build.** In plan the model can only read. Tab changes the mode.
- **Know what fills the memory of the model.** Files, commands and answers are counted. When it gets tight, the talk is made shorter and you can read the summary.
- **Work without a model.** Search, outlines, places where a name is used, patches with a question, and commands need no connection.
- **Use it in scripts.** `greenbar ask --json` gives one answer. What the call does not allow is refused.
- **Share with the team.** Models without keys on laptops, a ceiling in dollars for each person, commands and agents with versions and approval, rules for every computer, and shared talks with comments beside the line.

## Who may allow what

| | can forbid | can ask for a question | can allow without one |
| --- | --- | --- | --- |
| You, on your computer | yes | yes | yes |
| `greenbar.json` in the project | yes | yes | only after you have read and trusted it |
| The team server | yes | yes | never |
| The model, files and command output | never | never | never |

A line such as `go test ./... && git push` is taken apart first. If one of its commands is forbidden, the whole line is. A line with more than one program, or with parts that only the shell fills in, such as `$(...)`, never runs without a question, also when each command alone would.

## Screenshots

| A command waits for a yes too | On paper colours |
| --- | --- |
| ![A command in the terminal](docs/screenshots/terminal-command.jpg) | ![The light theme](docs/screenshots/terminal-paper.jpg) |

**A shared talk with comments beside the line**

![Shared talk](docs/screenshots/talk.jpg)

| Costs and ceilings | A command waiting for approval |
| --- | --- |
| ![Costs](docs/screenshots/costs.jpg) | ![Approval](docs/screenshots/command.jpg) |

| Overview | Rules for every computer |
| --- | --- |
| ![Overview](docs/screenshots/dashboard.jpg) | ![Rules](docs/screenshots/rules.jpg) |

| Team and roles | Billing |
| --- | --- |
| ![Team](docs/screenshots/team.jpg) | ![Billing](docs/screenshots/billing.jpg) |

| Home page | Phone |
| --- | --- |
| ![Home](docs/screenshots/home.jpg) | ![Phone](docs/screenshots/phone-talk.jpg) |

## The terminal program

Build it from this repository. The result is one file without other parts.

```bash
go build -o greenbar ./cmd/greenbar
./greenbar help
./greenbar outline main.go
```

Give it a model of your own:

```bash
export GREENBAR_MODEL_URL=http://127.0.0.1:11434/v1
export GREENBAR_MODEL=open-coder
export GREENBAR_MODEL_KEY=        # if the service wants one
./greenbar
```

Or connect it to the team server. It shows a code, and you type the code on the website under **Devices**:

```bash
./greenbar connect http://127.0.0.1:8080
```

| In a talk | |
| --- | --- |
| Tab | change between plan and build |
| `@` | name a file |
| `!go test ./...` | run a command yourself; the model sees the output |
| `/find`, `/where`, `/outline` | look around, without a model |
| `/patch file` | apply a patch after a question |
| `/undo`, `/redo` | take the last change back, make it again |
| `/context`, `/compact` | what fills the memory of the model; make the talk shorter |
| `/share team` | show what would be sent, then send it |
| Esc | stop the answer or the command |

`greenbar init` writes a first `greenbar.json` with rules, and `GREENBAR.md` with notes for the model. Rules look like this:

```json
{
  "rights": [
    {"tool": "edit", "match": "docs/**", "say": "always"},
    {"tool": "run", "match": "go test *", "say": "always"},
    {"tool": "run", "match": "git push *", "say": "never", "note": "The release script does this"}
  ]
}
```

## The team server

The server never runs code and has no access to the files on a developer's computer. What the model is asked does pass through it on the way to the model, including the parts of files the model has read. The text of an answer is kept for ten minutes, so that a broken connection does not lead to a second paid question. Tokens and costs are kept for the bill. A talk is stored only when its owner shares it.

- **Devices.** Each computer has its own key, which opens only the settings, the models and the sharing. It can be disconnected at any time and stops when the person leaves the team.
- **Models and connections.** Keys are encrypted on the server and never shown again. Developers see only the short name.
- **Costs.** The most a question can cost is set aside before it is sent, so many questions at once cannot pass the ceiling.
- **Commands and agents.** Somebody writes a version, somebody else approves it, and an earlier one can be put back.
- **Talks.** Private, for the team, or with a link that ends. Known kinds of secrets are masked, and the whole text is shown before it leaves. Private talks stay private from owners too.

## Business features in every workspace

| Area | What is included |
| --- | --- |
| Public site | Home, features, pricing, about, FAQ, blog, contact, status, API docs, terms, privacy, sitemap |
| Accounts | Sign-up, sign-in, password reset, device list, rate limits |
| Teams | Several workspaces per user, email invitations, seat limits |
| Billing | Plans with enforced limits, invoices, manual payment approval, Stripe Checkout with signed webhooks |
| Support | Ticket threads between customers and staff |
| API | REST API, scoped keys (read-only or read and write), 120 requests a minute per key |
| Data | Search, filters and CSV export for rules, models, connections and costs, Markdown export for talks |
| Administration | Users, workspaces, invoices, support desk, messages, blog, email log, audit log, settings |
| Live updates | Notifications over server-sent events |

## Roles

| Role | Access |
| --- | --- |
| Owner | Everything in the workspace, including plan and payments |
| Manager | Rules, connections, models, ceilings, approval of commands and agents, team, API keys, all computers, activity log |
| Editor | Ask models through the server, share talks and comment, write commands and agents for approval |
| Viewer | Read shared talks, rules and commands, connect a computer for them. No questions to models |
| Support (platform) | Users and workspaces (read), tickets, contact messages |
| Administrator (platform) | The whole installation |

## Quick start

You need Go 1.27 or newer, or Docker.

```bash
git clone https://github.com/imranbru99/opencode-alternative-source-code.git
cd opencode-alternative-source-code
go run . -demo
```

Open http://127.0.0.1:8080 and sign in with `owner@demo.test` and `demo-pass-2026`. The same password works for `admin@`, `support@`, `manager@`, `editor@` and `viewer@demo.test`. The `-demo` flag is for local testing only.

### Production

```bash
cp .env.example .env
# set BASE_URL, ADMIN_EMAIL and ADMIN_PASSWORD in .env
docker compose up -d --build
```

Put a reverse proxy with HTTPS in front of port 8080 and set `TRUST_PROXY=true` in `.env`, so that limits count each visitor and not the proxy. The proxy has to add the visitor's address to `X-Forwarded-For`, and port 8080 should be reachable only through it. Back up the `data` volume: it holds the database and the encryption key.

## Connecting a language model

Greenbar works with any service that speaks the chat completions protocol with tool calls, rented or on your own machine. A small model that cannot call tools can still answer questions, but it cannot look at files by itself.

For a team, add the address and the key under **Connections**, then add the model with its size and prices under **Models**. For yourself alone, set the three `GREENBAR_MODEL` variables shown above.

Keys on the server are stored encrypted with AES-GCM. On your own computer they stay in the environment or in a file only you can read.

To let workspaces use a model on a private address, set `ALLOW_PRIVATE_NETWORK=true`. It is off by default so that users cannot reach your internal network.

## Technology

- Go with the standard library HTTP server, router and templates
- SQLite in WAL mode through a pure Go driver, so there is no CGO and no separate database
- Server-rendered pages with a small amount of plain JavaScript, no front-end build step
- One binary with every template and asset embedded
- PBKDF2 password hashing, cross-origin request protection, content security policy, private-address blocking for outgoing requests

```
main.go              start-up and shutdown of the server
cmd/greenbar         the terminal program
internal/tui         screen, input and slash commands
internal/chat        talks, tools of the model, running commands
internal/folder      reading and writing inside the project only
internal/rights      rules, taking command lines apart
internal/change      differences, patches, undo
internal/link        connection to the team server
internal/platform    accounts, roles, billing, support, administration, module engine
internal/agent       model client and network safety
internal/app         devices, model relay, costs, commands, talks
web                  templates, styles, scripts
```

Run the checks with `go vet ./... && go test ./...`.

## Known limits

- **Commands are not in a sandbox.** A command you allow runs with your rights and can reach everything you can. The rules decide when you are asked, not what a command can do.
- Greenbar has been tested with a stand-in model, not with a commercial service. Quality depends on the model you choose.
- The full screen was tested on Linux. The program compiles for macOS and Windows but was not run there.
- Masking finds common forms of secrets, not all of them. Read a talk before you share it.
- Outlines and places where a name is used are found by patterns, without a language server.
- Tokens are estimated before a question. The bill uses the numbers of the service when it sends them.
- One server process per database. SQLite suits small and medium teams, not multi-server clusters.
- Paid plans last one month and are renewed by a new payment. There is no automatic card renewal.
- The Docker files are provided as a starting point and were not run in the release checks.
- Stripe and email need your own accounts and keys. Test them with your credentials before launch.
- The terms and privacy pages are templates and need legal review.

## License

[MIT](LICENSE)

## Notice

Greenbar is an independent project, written from scratch. It is not connected with OpenCode or its makers and contains none of their code or artwork. The name OpenCode is used only to say what kind of software this is an alternative to.

## Contact

Built and maintained by **Imran Ahmed**. For custom development, installation, integrations or a tailored version of this project:

- Contact: https://imrandev.bd/contact
- Website: https://imrandev.bd
- GitHub: https://github.com/imranbru99
