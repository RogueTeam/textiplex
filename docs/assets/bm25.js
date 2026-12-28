// The chart of docs/searching/ranking.html: how many points a word gives, by how
// many times it occurs and how long the text is. The formula is the one of
// query.ScalarAccumulateBM25 without the rarity of the word.
(function () {
	"use strict";

	const svg = (tag, attributes, text) => {
		const node = document.createElementNS("http://www.w3.org/2000/svg", tag);
		for (const [name, value] of Object.entries(attributes)) node.setAttribute(name, value);
		if (text !== undefined) node.textContent = text;
		return node;
	};
	const points = (times, length, saturation, penalty) =>
		times * (saturation + 1) / (times + saturation * (1 - penalty + penalty * length));

	const figure = document.getElementById("bm25");
	const lengths = [["half the average", 0.5], ["the average", 1], ["twice the average", 2]];
	const most = 12; // times
	const top = 3.5; // points
	const [left, right, up, down] = [40, 700, 16, 264];
	const x = (times) => left + (right - left) * times / most;
	const y = (value) => down - (down - up) * value / top;

	// ---- the dials ----

	const dials = document.createElement("div");
	dials.className = "dials";
	const dial = (name, min, max, step, value) => {
		const label = document.createElement("label");
		const output = document.createElement("output");
		const input = document.createElement("input");
		Object.assign(input, { type: "range", min, max, step, value });
		label.append(name, output, input);
		dials.append(label);
		input.addEventListener("input", draw);
		return () => {
			output.textContent = input.value;
			return Number(input.value);
		};
	};
	const readTimes = dial("Times the word occurs", 1, most, 1, 2);
	const readSaturation = dial("BM25Saturation", 0.1, 2.5, 0.1, 1.2);
	const readPenalty = dial("BM25LengthPenalty", 0, 1, 0.05, 0.75);
	const times = dials.querySelector("input");

	// ---- the chart ----

	const chart = svg("svg", { viewBox: "0 0 720 310", role: "img", "aria-label": "Points that a word gives by the times it occurs, for three lengths of text. The table below has the values" });
	for (let value = 0; value <= 3; value++) {
		chart.append(svg("path", { class: "grid", d: `M${left} ${y(value)}H${right}` }), svg("text", { class: "soft small", x: left - 10, y: y(value) + 4, "text-anchor": "end" }, value));
	}
	for (let count = 0; count <= most; count += 2) {
		chart.append(svg("text", { class: "soft small", x: x(count), y: down + 20, "text-anchor": "middle" }, count));
	}
	chart.append(svg("text", { class: "soft small", x: (left + right) / 2, y: down + 40, "text-anchor": "middle" }, "times the word occurs"));
	const limit = svg("path", { class: "limit" });
	const limitName = svg("text", { class: "soft small", x: right, "text-anchor": "end" });
	const guide = svg("path", { class: "guide" });
	chart.append(limit, limitName, guide);
	const lines = lengths.map((_, i) => {
		const line = svg("path", { class: "curve step" + i });
		const dot = svg("circle", { class: "mark step" + i, r: 5 });
		chart.append(line, dot);
		return [line, dot];
	});

	const legend = document.createElement("ul");
	legend.className = "legend";
	const values = lengths.map(([name], i) => {
		const item = document.createElement("li");
		const value = document.createElement("strong");
		const swatch = document.createElement("span");
		swatch.className = "step" + i;
		item.append(swatch, "text of ", name, " ", value);
		legend.append(item);
		return value;
	});

	function draw() {
		const [count, saturation, penalty] = [readTimes(), readSaturation(), readPenalty()];
		lengths.forEach(([, length], i) => {
			let d = "";
			for (let step = 0; step <= most * 10; step++) {
				d += (step ? "L" : "M") + x(step / 10).toFixed(1) + " " + y(points(step / 10, length, saturation, penalty)).toFixed(1);
			}
			const value = points(count, length, saturation, penalty);
			lines[i][0].setAttribute("d", d);
			lines[i][1].setAttribute("cx", x(count));
			lines[i][1].setAttribute("cy", y(value));
			values[i].textContent = value.toFixed(2);
		});
		limit.setAttribute("d", `M${left} ${y(saturation + 1)}H${right}`);
		limitName.setAttribute("y", y(saturation + 1) - 7);
		limitName.textContent = "never more than " + (saturation + 1).toFixed(1);
		guide.setAttribute("d", `M${x(count)} ${up}V${down}`);
	}
	chart.addEventListener("pointermove", (event) => {
		const box = chart.getBoundingClientRect();
		const at = Math.round(((event.clientX - box.left) / box.width * 720 - left) / (right - left) * most);
		times.value = Math.min(most, Math.max(1, at));
		draw();
	});

	draw();
	figure.prepend(dials, legend, chart);
})();
