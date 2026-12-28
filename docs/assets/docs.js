// Everything around the text of a page: icon, header, sidebar, contents of the
// page, search, colors of the code and copy buttons. The pages are complete
// without it.
// It is a plain script and loads nothing over the network, so the documentation
// also works from a folder, opened with file://.
(function () {
	"use strict";

	const root = new URL("..", document.currentScript.src).href;
	let here = decodeURI(location.href.split(/[?#]/)[0]).slice(decodeURI(root).length);
	if (here === "" || here.endsWith("/")) here += "index.html";
	if (!here.endsWith(".html")) here += ".html"; // GitHub Pages also serves pages without it

	// element("a", {href: "x"}, "text", child...)
	function element(tag, attributes, ...children) {
		const node = document.createElement(tag);
		for (const [name, value] of Object.entries(attributes || {})) node.setAttribute(name, value);
		node.append(...children);
		return node;
	}

	document.head.append(element("link", { rel: "icon", href: root + "assets/icon.svg" }));

	const main = document.querySelector("main");
	main.id = "main";

	// ---- sidebar ----

	const side = element("nav", { class: "side", "aria-label": "Contents" });
	const pages = [];
	for (const group of window.docsNav) {
		const list = element("ul");
		let open = false;
		for (const [path, title] of group.Pages) {
			pages.push([path, title]);
			const link = element("a", { href: root + path }, title);
			if (path === here) {
				link.setAttribute("aria-current", "page");
				open = true;
			}
			list.append(element("li", null, link));
		}
		const details = element("details", null, element("summary", null, group.Title), list);
		details.open = open;
		side.append(details);
	}
	side.append(element("a", { class: "letters", href: root + "a-z.html" }, "Index from A to Z"));

	const columns = element("div", { class: "columns" });
	main.replaceWith(columns);
	columns.append(side, main);

	// ---- contents of this page ----

	const headings = new Map(); // to their text
	for (const heading of main.querySelectorAll("h2[id], h3[id]")) {
		if (heading.closest(".map, .az")) continue;
		headings.set(heading, heading.textContent);
		heading.append(element("a", { class: "anchor", href: "#" + heading.id, "aria-label": "Link to this section" }, "#"));
	}
	if (headings.size > 1) {
		const list = element("ul");
		const links = new Map();
		for (const [heading, text] of headings) {
			const link = element("a", { href: "#" + heading.id }, text);
			links.set(heading, link);
			const item = element("li", null, link);
			const last = list.lastElementChild;
			if (heading.tagName === "H3" && last) {
				if (!last.querySelector("ul")) last.append(element("ul"));
				last.querySelector("ul").append(item);
			} else {
				list.append(item);
			}
		}
		columns.append(element("nav", { class: "toc", "aria-label": "On this page" }, element("strong", null, "On this page"), list));

		// The section being read is the last one whose heading went past the top
		let waiting = false;
		const follow = () => {
			waiting = false;
			let current = headings.keys().next().value;
			for (const heading of headings.keys()) {
				if (heading.getBoundingClientRect().top < 120) current = heading;
			}
			for (const [heading, link] of links) link.classList.toggle("now", heading === current);
		};
		addEventListener("scroll", () => { if (!waiting) { waiting = true; requestAnimationFrame(follow); } }, { passive: true });
		follow();
	}

	// ---- previous and next ----

	const at = pages.findIndex(([path]) => path === here);
	if (at >= 0) {
		const turn = element("nav", { class: "turn", "aria-label": "Previous and next page" });
		if (at > 0) turn.append(element("a", { href: root + pages[at - 1][0], rel: "prev" }, "Previous: " + pages[at - 1][1]));
		if (at < pages.length - 1) turn.append(element("a", { href: root + pages[at + 1][0], rel: "next" }, "Next: " + pages[at + 1][1]));
		main.append(turn);
	}

	// ---- code ----

	const words = {
		go: /(\/\/[^\n]*|\/\*[\s\S]*?\*\/)|("(?:\\.|[^"\\\n])*"|`[^`]*`|'(?:\\.|[^'\\\n])+')|\b(break|case|chan|const|continue|default|defer|else|fallthrough|for|func|go|goto|if|import|interface|map|package|range|return|select|struct|switch|type|var|nil|true|false)\b/g,
		sh: /(^#[^\n]*|\s#[^\n]*)|("(?:\\.|[^"\\])*"|'[^']*')|()/gm,
	};
	const escapes = { "&": "&amp;", "<": "&lt;", ">": "&gt;" };
	const escape = (text) => text.replace(/[&<>]/g, (character) => escapes[character]);
	for (const pre of main.querySelectorAll("pre")) {
		const text = pre.textContent;
		const language = pre.dataset.example ? "go" : pre.dataset.lang;
		if (language === "diff") {
			pre.innerHTML = text.split("\n").map((line) => {
				const kind = line[0] === "+" ? "add" : line[0] === "-" ? "del" : "";
				return kind ? `<span class="${kind}">${escape(line)}</span>` : escape(line);
			}).join("\n");
		} else if (words[language]) {
			let end = 0;
			let colored = "";
			for (const match of text.matchAll(words[language])) {
				if (match[0] === "") continue;
				const kind = match[1] ? "c" : match[2] ? "s" : "k";
				colored += escape(text.slice(end, match.index)) + `<span class="${kind}">${escape(match[0])}</span>`;
				end = match.index + match[0].length;
			}
			pre.innerHTML = colored + escape(text.slice(end));
		}
		pre.tabIndex = 0; // so that the keyboard can scroll it
		if (pre.dataset.output || pre.dataset.lang === "text") continue;
		const button = element("button", { type: "button" }, "Copy");
		button.addEventListener("click", () => {
			const copied = () => {
				button.textContent = "Copied";
				setTimeout(() => { button.textContent = "Copy"; }, 1500);
			};
			if (navigator.clipboard) {
				navigator.clipboard.writeText(text).then(copied, () => {});
				return;
			}
			// No clipboard API outside https, as when the page is a local file
			const area = element("textarea");
			area.value = text;
			document.body.append(area);
			area.select();
			if (document.execCommand("copy")) copied();
			area.remove();
		});
		const frame = element("div", { class: "code" });
		pre.replaceWith(frame);
		frame.append(pre, button);
	}
	for (const table of main.querySelectorAll("table")) {
		if (table.closest(".scroll")) continue;
		const frame = element("div", { class: "scroll" });
		table.replaceWith(frame);
		frame.append(table);
	}

	// ---- header ----

	const header = document.querySelector("header.top");
	const input = element("input", { type: "search", placeholder: "Search", "aria-label": "Search the documentation", autocomplete: "off", spellcheck: "false" });
	const results = element("ol", { class: "results", hidden: "" });
	const contents = element("button", { type: "button", class: "contents", "aria-expanded": "false" }, "Contents");
	contents.addEventListener("click", () => {
		const open = document.body.classList.toggle("contents-open");
		contents.setAttribute("aria-expanded", String(open));
		if (open) scrollTo(0, 0);
	});
	const theme = element("button", { type: "button", class: "theme" });
	const dark = () => (document.documentElement.dataset.theme || (matchMedia("(prefers-color-scheme: dark)").matches ? "dark" : "light")) === "dark";
	const nameTheme = () => { theme.textContent = dark() ? "Light" : "Dark"; };
	theme.addEventListener("click", () => {
		document.documentElement.dataset.theme = dark() ? "light" : "dark";
		try { localStorage.setItem("textiplex-docs-theme", document.documentElement.dataset.theme); } catch { /* not remembered, no harm */ }
		nameTheme();
	});
	nameTheme();
	header.append(element("div", { class: "search" }, input, results), theme, contents);
	document.body.prepend(element("a", { class: "skip", href: "#main" }, "Skip to the text"));

	// ---- search ----

	let sections; // of assets/search.js, which loads the first time it is needed
	function load(then) {
		if (sections) return then();
		if (document.getElementById("search-index")) return;
		const script = element("script", { id: "search-index", src: root + "assets/search.js" });
		script.addEventListener("load", () => {
			sections = window.docsSearch.map(([path, id, page, heading, text, terms]) => ({ path, id, page, heading, text, low: { page: page.toLowerCase(), heading: heading.toLowerCase(), text: text.toLowerCase(), terms: terms.toLowerCase() } }));
			then();
		});
		document.head.append(script);
	}

	function find() {
		const terms = input.value.toLowerCase().split(/\s+/).filter(Boolean);
		results.replaceChildren();
		results.hidden = terms.length === 0;
		if (terms.length === 0) return;

		// A section matches if it has every word. Titles and the terms of the index
		// from A to Z weigh more than text, whole words more than beginnings of words.
		const found = [];
		for (const section of sections) {
			let score = 0;
			for (const term of terms) {
				let best = 0;
				for (const [where, weight] of [["heading", 8], ["terms", 6], ["page", 5], ["text", 1]]) {
					const position = section.low[where].indexOf(term);
					if (position < 0) continue;
					const starts = position === 0 || !/[a-z0-9]/.test(section.low[where][position - 1]);
					const ends = !/[a-z0-9]/.test(section.low[where][position + term.length] || " ");
					best += weight * (starts ? (ends ? 3 : 2) : 1);
				}
				if (best === 0) { score = 0; break; }
				score += best;
			}
			if (score > 0) found.push([score, section]);
		}
		found.sort((a, b) => b[0] - a[0]);

		if (found.length === 0) {
			results.append(element("li", null, element("p", null, "Nothing has all of these words. Try fewer, or look in the ", element("a", { href: root + "a-z.html", style: "display: inline; text-decoration: underline" }, "index from A to Z"), ".")));
			return;
		}
		for (const [, section] of found.slice(0, 20)) {
			const title = section.heading === section.page ? section.page : section.page + ": " + section.heading;
			const position = Math.max(0, section.low.text.indexOf(terms[0]) - 50);
			const start = position === 0 ? 0 : section.text.indexOf(" ", position) + 1;
			const excerpt = element("span");
			let rest = (start > 0 ? "… " : "") + section.text.slice(start, start + 170) + (section.text.length > start + 170 ? " …" : "");
			for (;;) {
				let first = -1;
				let length = 0;
				for (const term of terms) {
					const index = rest.toLowerCase().indexOf(term);
					if (index >= 0 && (first < 0 || index < first)) { first = index; length = term.length; }
				}
				if (first < 0) break;
				excerpt.append(rest.slice(0, first), element("mark", null, rest.slice(first, first + length)));
				rest = rest.slice(first + length);
			}
			excerpt.append(rest);
			results.append(element("li", null, element("a", { href: root + section.path + (section.id ? "#" + section.id : "") }, element("strong", null, title), excerpt)));
		}
	}

	input.addEventListener("focus", () => load(find));
	input.addEventListener("input", () => load(find));
	addEventListener("keydown", (event) => {
		const typing = /^(INPUT|TEXTAREA|SELECT)$/.test(document.activeElement.tagName);
		if (event.key === "/" && !typing) {
			event.preventDefault();
			input.focus();
		} else if (event.key === "Escape") {
			results.hidden = true;
			input.blur();
		} else if (header.contains(document.activeElement) && !results.hidden) {
			const links = [...results.querySelectorAll("a")];
			const index = links.indexOf(document.activeElement);
			if (event.key === "Enter" && index < 0 && links.length > 0) links[0].click();
			else if (event.key === "ArrowDown" && links.length > 0) links[Math.min(index + 1, links.length - 1)].focus();
			else if (event.key === "ArrowUp" && index >= 0) (links[index - 1] || input).focus();
			else return;
			event.preventDefault();
		}
	});
	addEventListener("click", (event) => {
		if (!header.contains(event.target)) results.hidden = true;
		else if (event.target.closest(".results a")) { results.hidden = true; }
	});
})();
