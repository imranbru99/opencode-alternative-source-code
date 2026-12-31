package app

import "github.com/imranbru99/opencode-alternative-source-code/internal/platform"

// Brand describes the product on the public pages.
var Brand = platform.Brand{
	Name:        "Greenbar",
	Tagline:     "Your code, line by line, and your yes before it changes",
	Description: "Greenbar is an open source coding agent for the terminal, with a server for the team. A model reads, searches and proposes edits; you see each one as a difference and decide. Self-hosted, in Go.",
	Repo:        "https://github.com/imranbru99/opencode-alternative-source-code",
	Features: []platform.Feature{
		{Icon: "code", Title: "One program, no installation", Text: "Greenbar is a single file for Linux, macOS and Windows. It runs in the terminal you already use, also in a narrow one, over a slow connection or without colors."},
		{Icon: "check", Title: "Two modes", Text: "In plan the model can only read. In build it can propose edits and commands. Tab changes between them."},
		{Icon: "clock", Title: "A way back", Text: "Every change can be taken back and made again, also when a file was created or deleted. If somebody else changed the file in between, Greenbar says so and leaves it alone."},
		{Icon: "chart", Title: "A full memory is no surprise", Text: "You see what fills the memory of the model: files, commands, answers. When it gets tight, the talk is made shorter, and you can read the summary."},
		{Icon: "search", Title: "Useful without a model", Text: "Search, an outline of each file, every place where a name is used, patches with a question before they are applied. None of it needs a connection."},
		{Icon: "bolt", Title: "For scripts as well", Text: "One question on the command line gives one answer, as text or as JSON. What the call does not allow is refused, because nobody is there to ask."},
	},
	FAQ: []platform.QA{
		{Q: "Does the server see my code?", A: "It has no access to your files. It sees two things: the questions you send to a model through it, which it passes on and keeps for ten minutes so that a lost connection does not cost you the answer, and the talks you decide to share. If you use a model with your own key, your questions do not touch the server at all."},
		{Q: "Which models work?", A: "Every service that speaks the common chat completions protocol, including programs that run a model on your own hardware. The model should be able to use tools. Without tools it can still answer questions about files you name."},
		{Q: "Can my team allow a command on my computer?", A: "No. A team can only make rules stricter. What runs without a question is decided by the file greenbar.json in the project, and only after you have read it and said that you trust it. If the file changes, you are asked again."},
		{Q: "What if a file tells the model to do something harmful?", A: "Files, output and answers are treated as text. They cannot give rights or change settings. The model may still be talked into proposing something bad, so every edit and command is shown to you first, unless you allowed it."},
		{Q: "Is a command I allow run in a sandbox?", A: "No. It runs with your rights, like a command you type yourself. The question shows the whole command, and a line made of several commands is only allowed when each of them is."},
		{Q: "What happens when the ceiling is reached?", A: "Before a question goes out, the server sets aside the most it can cost. If that is more than what is left for the month, the question is not sent and you are told why. Afterwards the real cost is booked."},
		{Q: "Are secrets removed from what I share?", A: "Keys, tokens and passwords in the usual forms are hidden, on your computer and once more on the server. No program finds every secret, so the whole text is shown to you before it is sent."},
		{Q: "Can I use it alone?", A: "Yes. The terminal program works without a server. Give it the address, the name and the key of a model, and nothing else is needed."},
	},
	Plans: []platform.Plan{
		{Key: "solo", Name: "Solo", Blurb: "For trying it out, or for one person with two computers.", Price: 0, Limits: map[string]int64{"seats": 2, "requests": 300}, Perks: []string{"2 people", "300 questions a month through the server", "Rules, commands and shared talks"}},
		{Key: "crew", Name: "Crew", Blurb: "For a team that works on the same code every day.", Price: 2900, Limits: map[string]int64{"seats": 12, "requests": 15000}, Perks: []string{"12 people", "15,000 questions a month through the server", "Ceilings for each person"}},
		{Key: "house", Name: "House", Blurb: "For several teams under one roof.", Price: 11900, Limits: map[string]int64{"seats": 80, "requests": -1}, Perks: []string{"80 people", "No limit on questions", "Ceilings for each person"}},
	},
	Nav: []platform.NavItem{
		{Href: "/app/talks", Label: "Shared talks", Icon: "chat"},
		{Href: "/app/recipes", Label: "Commands and agents", Icon: "bolt"},
		{Href: "/app/rules", Label: "Rules", Icon: "shield"},
		{Href: "/app/models", Label: "Models", Icon: "brain"},
		{Href: "/app/connections", Label: "Connections", Icon: "plug", Min: "manager"},
		{Href: "/app/costs", Label: "Costs", Icon: "chart"},
		{Href: "/app/devices", Label: "Devices", Icon: "cpu"},
	},
	Metrics: map[string]string{"requests": "questions through the server"},
	About: []string{
		"For decades programs were read on green-striped paper. A listing came out of the printer, somebody took a pencil and went through it line by line, and only then did anything change.",
		"Greenbar brings that habit to work with language models. A model is quick at reading a strange project and at writing a first version. It is not the one who has to live with the result. So it proposes, and you go through the lines.",
		"The program runs in the terminal, next to your code. The server is for what a team wants to have in common: which models are used and what they may cost, which commands need a second look, instructions that proved useful, and talks worth reading again.",
		"Both parts are in one repository, written in Go, and you run them yourself.",
	},
	DocsIntro: "The terminal program, the file greenbar.json, and the interface for your own programs.",
	Post: platform.Post{Title: "How to read a change a model has written", Summary: "Five questions that take two minutes and catch most of what goes wrong.", Body: `A change written by a model looks finished. The names fit, the comment sounds right, the code compiles. That is exactly why it is easy to say yes too early. These five questions help.

What did I ask for? Read the difference with your own sentence next to it. Models like to do a little more than they were asked: a renamed variable here, a tidied function there. Each extra line is one you have to check and one that hides the lines that matter. Say no and ask for the change alone.

What disappeared? Most eyes go to the green lines. Go through the red ones first. A lost check, a lost error or a lost comment about a strange case is where trouble starts, because nobody notices something that is no longer there.

Where else is this used? A function that now returns something slightly different is fine in the file you see. Look at every place that calls it. In Greenbar that is /where and the name, and it needs no model.

What happens at the edges? Nothing in the list, one thing, the last day of the month, a name with an accent, two people at once. Ask the model which of these it has thought of. Then look for the line that handles each one, because the answer alone proves nothing.

How would I notice that it is wrong? If there is a test that fails without the change and passes with it, you are done. If there is none, ask for the test first, look at it fail, and only then say yes to the change.

And if you cannot explain a line, do not take it. You will be the one who is asked about it in half a year.`},
}
