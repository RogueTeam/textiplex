// The color theme first, so that the page does not flash with the other one.
try {
	const theme = localStorage.getItem("textiplex-docs-theme");
	if (theme) document.documentElement.dataset.theme = theme;
} catch { /* no storage, the theme of the system */ }

// The pages in reading order, by path and title: the sidebar, the previous and
// next links and the home page come from here. The list has to be valid JSON, go
// test ./docs reads it too.
window.docsNav = [
	{"Title": "Start", "Pages": [
		["start/install.html", "Installation"],
		["start/first-index.html", "Your first index"],
		["start/concepts.html", "How it works"]
	]},
	{"Title": "Indexing", "Pages": [
		["indexing/fields.html", "Fields"],
		["indexing/ids.html", "Document ids"],
		["indexing/text.html", "Text"],
		["indexing/keywords.html", "Keywords"],
		["indexing/numbers.html", "Numbers"],
		["indexing/dates.html", "Dates and durations"],
		["indexing/positions.html", "Positions"],
		["indexing/batches.html", "Batches"],
		["indexing/writer.html", "Writing and merging"],
		["indexing/updates.html", "Updates and deletes"]
	]},
	{"Title": "Searching", "Pages": [
		["searching/reader.html", "Reader"],
		["searching/sample-library.html", "The sample library"],
		["searching/query-language.html", "Query language"],
		["searching/phrases.html", "Phrases and proximity"],
		["searching/ranges.html", "Ranges and filters"],
		["searching/fuzzy.html", "Fuzzy terms"],
		["searching/ranking.html", "Ranking"],
		["searching/sorting.html", "Sorting and paging"],
		["searching/user-input.html", "Search boxes"],
		["searching/queries-in-code.html", "Queries in code"]
	]},
	{"Title": "Text analysis", "Pages": [
		["analysis/tokenizers.html", "Tokenizers"],
		["analysis/english.html", "English"],
		["analysis/spanish.html", "Spanish"],
		["analysis/custom.html", "Your own tokenizer"]
	]},
	{"Title": "Recipes", "Pages": [
		["recipes/products.html", "Product catalog"],
		["recipes/logs.html", "Logs and events"],
		["recipes/autocomplete.html", "Autocomplete"],
		["recipes/highlight.html", "Highlighting"],
		["recipes/languages.html", "Several languages"],
		["recipes/service.html", "A search service"]
	]},
	{"Title": "Operating", "Pages": [
		["operating/performance.html", "Performance"],
		["operating/memory.html", "Memory and disk"],
		["operating/reliability.html", "Reliability"],
		["operating/limits.html", "Limits"],
		["operating/troubleshooting.html", "Troubleshooting"]
	]},
	{"Title": "Reference", "Pages": [
		["reference/packages.html", "Packages"],
		["reference/textiplex.html", "Package textiplex"],
		["reference/fields.html", "Package fields"],
		["reference/storage.html", "Package storage"],
		["reference/query.html", "Package query"],
		["reference/dorks.html", "Package dorks"],
		["reference/tokenizer.html", "Package tokenizer"],
		["reference/other.html", "Other packages"],
		["reference/grammar.html", "Query grammar"],
		["reference/file-format.html", "File format"],
		["reference/errors.html", "Errors"],
		["reference/settings.html", "Settings"],
		["reference/glossary.html", "Glossary"]
	]},
	{"Title": "Maintainers", "Pages": [
		["maintainers/index.html", "For maintainers"],
		["maintainers/architecture.html", "Architecture"],
		["maintainers/building.html", "Inside indexing"],
		["maintainers/storage.html", "Inside the file"],
		["maintainers/merging.html", "Inside merging"],
		["maintainers/querying.html", "Inside a query"],
		["maintainers/scoring.html", "Inside scoring"],
		["maintainers/style.html", "Code style"],
		["maintainers/testing.html", "Testing"],
		["maintainers/measuring.html", "Measuring"],
		["maintainers/comparison.html", "Comparing with other engines"],
		["maintainers/releases.html", "Commits and releases"],
		["maintainers/writing-docs.html", "Writing documentation"]
	]},
	{"Title": "Extending textiplex", "Pages": [
		["extending/new-field.html", "A new kind of field"],
		["extending/new-tokenizer.html", "A new tokenizer"],
		["extending/new-syntax.html", "New query syntax"],
		["extending/new-score.html", "A new score"],
		["extending/new-format.html", "A new file version"]
	]}
];
