const draftForm = document.querySelector(".panel-form");
const draftToken = draftForm ? draftForm.dataset.draftToken || newDraftToken() : "";
let stopDraft = () => {};

function newDraftToken() {
	if (window.crypto && typeof window.crypto.randomUUID === "function") {
		return window.crypto.randomUUID();
	}
	return Date.now().toString(36) + Math.random().toString(36).slice(2);
}

const fold = (text) => text.normalize("NFD").replace(/[\u0300-\u036f]/g, "").replace(/ł/g, "l").replace(/Ł/g, "l").toLowerCase();
const noEnter = (input) => input.addEventListener("keydown", (event) => {
	if (event.key === "Enter") {
		event.preventDefault();
	}
});

let unsaved = () => false;
let askDiscard = null;

const leave = (link) => {
	if (!draftForm || !link.hasAttribute("data-discard")) {
		window.location.href = link.href;
		return;
	}
	if (askDiscard && unsaved()) {
		askDiscard(link);
		return;
	}

	discard(link);
};

const discard = (link) => {
	stopDraft();
	fetch("/draft/discard", { method: "POST", body: new URLSearchParams({ draft_token: draftToken }) })
		.catch(() => {})
		.finally(() => {
			window.location.href = link.href;
		});
};

document.addEventListener("keydown", (event) => {
	if (event.key !== "Escape") {
		return;
	}

	if (closeThemes()) {
		return;
	}

	const asking = document.querySelector("[data-discard-confirm]:not([hidden])");
	if (asking) {
		asking.querySelector("[data-discard-keep]").click();
		return;
	}

	const close = document.querySelector("[data-close]");
	if (close) {
		leave(close);
	}
});

if (draftForm) {
	const tokenInput = document.createElement("input");
	tokenInput.type = "hidden";
	tokenInput.name = "draft_token";
	tokenInput.value = draftToken;
	draftForm.append(tokenInput);

	let timer = 0;
	let dirty = false;
	stopDraft = () => {
		clearTimeout(timer);
		dirty = false;
	};

	const send = (keepalive) => {
		clearTimeout(timer);
		if (!dirty) {
			return;
		}
		dirty = false;

		const data = new URLSearchParams(new FormData(draftForm));
		if (draftForm.dataset.edit) {
			data.set("edit", draftForm.dataset.edit);
		}
		fetch("/draft", { method: "POST", body: data, keepalive: keepalive === true }).catch(() => {});
	};

	const later = () => {
		dirty = true;
		clearTimeout(timer);
		timer = setTimeout(send, 400);
	};

	draftForm.addEventListener("input", later);
	draftForm.addEventListener("change", later);
	draftForm.addEventListener("submit", () => stopDraft());
	window.addEventListener("pagehide", () => send(true));

	for (const link of draftForm.querySelectorAll("[data-discard]")) {
		link.addEventListener("click", (event) => {
			event.preventDefault();
			leave(link);
		});
	}

	const snapshot = () => {
		const data = new URLSearchParams(new FormData(draftForm));
		data.delete("draft_token");
		return data.toString();
	};
	let initial = null;
	setTimeout(() => {
		initial = snapshot();
	}, 0);
	unsaved = () => draftForm.hasAttribute("data-restored") || (initial !== null && snapshot() !== initial);

	const confirmDiscard = document.querySelector("[data-discard-confirm]");
	if (confirmDiscard) {
		const keep = confirmDiscard.querySelector("[data-discard-keep]");
		let pending = null;
		askDiscard = (link) => {
			pending = link;
			confirmDiscard.hidden = false;
			keep.focus();
		};
		keep.addEventListener("click", () => {
			confirmDiscard.hidden = true;
			pending = null;
			const field = draftForm.querySelector('[aria-invalid="true"]') ?? document.getElementById("content");
			if (field) {
				field.focus();
			}
		});
		confirmDiscard.querySelector("[data-discard-go]").addEventListener("click", () => {
			confirmDiscard.hidden = true;
			if (pending) {
				discard(pending);
			}
		});
	}
}

const replacedBox = document.querySelector('input[name="fixed_replaced"]');
if (replacedBox) {
	const content = document.getElementById("content");
	const changed = () => content.value.trim() !== replacedBox.dataset.savedContent.trim();
	let chosen = replacedBox.checked !== changed();
	replacedBox.addEventListener("change", () => {
		chosen = true;
	});
	content.addEventListener("input", () => {
		if (!chosen) {
			replacedBox.checked = changed();
		}
	});
}

const railToggle = document.querySelector("[data-rail-toggle]");
if (railToggle) {
	const setRail = (open) => {
		document.documentElement.classList.toggle("rail-open", open);
		railToggle.setAttribute("aria-expanded", String(open));
		railToggle.title = open ? "Zwiń menu" : "Rozwiń menu";
	};
	setRail(localStorage.getItem("rail-open") === "1");
	railToggle.addEventListener("click", () => {
		const open = !document.documentElement.classList.contains("rail-open");
		localStorage.setItem("rail-open", open ? "1" : "0");
		setRail(open);
	});
}

const menus = [...document.querySelectorAll(".week-menu, details[data-menu]")];
if (menus.length > 0) {
	document.addEventListener("click", (event) => {
		for (const menu of menus) {
			if (menu.open && !menu.contains(event.target)) {
				menu.open = false;
			}
		}
	});
	for (const menu of menus) {
		menu.addEventListener("toggle", () => {
			if (!menu.open) {
				return;
			}
			for (const other of menus) {
				if (other !== menu && other.open) {
					other.open = false;
				}
			}
		});
		menu.addEventListener("keydown", (event) => {
			if (event.key === "Escape" && menu.open) {
				event.stopPropagation();
				menu.open = false;
				menu.querySelector("summary").focus();
			}
		});
	}
}

const selectedDay = document.querySelector(".day.is-selected");
if (selectedDay) {
	selectedDay.scrollIntoView({ block: "start" });
}

const field = document.querySelector('[aria-invalid="true"]') ?? document.getElementById("content") ?? document.getElementById("feast");
if (field && document.activeElement !== field) {
	field.focus({ preventScroll: true });
}
if (field instanceof HTMLTextAreaElement || (field instanceof HTMLInputElement && field.type === "text")) {
	field.setSelectionRange(field.value.length, field.value.length);
}

const form = document.querySelector(".panel-form");
if (form) {
	const motion = window.matchMedia("(prefers-reduced-motion: reduce)").matches ? "auto" : "smooth";

	form.addEventListener("change", (event) => {
		const day = form.querySelector('input[name="day"]:checked')?.value;
		const time = form.querySelector('select[name="time"]').value;

		for (const section of document.querySelectorAll(".day")) {
			const selected = section.id === "d-" + day;
			section.classList.toggle("is-selected", selected);
			for (const mass of section.querySelectorAll(".mass")) {
				mass.classList.toggle("is-selected", selected && mass.dataset.time === time);
			}
		}
		for (const chip of document.querySelectorAll(".day-chip")) {
			chip.classList.toggle("is-selected", chip.dataset.day === day);
		}

		if (event.target.name === "day") {
			document.getElementById("d-" + day)?.scrollIntoView({ block: "start", behavior: motion });
		}
	});
}

const deceased = document.querySelector('.panel input[name="deceased"]');
const gregorian = document.querySelector('.panel input[name="gregorian"]');
if (deceased && gregorian) {
	gregorian.addEventListener("change", () => {
		if (gregorian.checked) {
			deceased.checked = true;
		}
	});
	deceased.addEventListener("change", () => {
		if (!deceased.checked) {
			gregorian.checked = false;
		}
	});
}

for (const input of document.querySelectorAll("[data-autosubmit]")) {
	input.addEventListener("change", () => {
		try {
			if (input.id) {
				sessionStorage.setItem("autosubmit-focus", input.id);
			}
		} catch {}
		input.form.submit();
	});
}

const busyForms = document.querySelectorAll("form[data-busy]");
for (const form of busyForms) {
	form.addEventListener("submit", () => {
		const button = form.querySelector('button[type="submit"]');
		if (!button || button.disabled) {
			return;
		}
		button.dataset.label = button.innerHTML;
		button.style.minWidth = button.offsetWidth + "px";
		button.disabled = true;
		button.classList.add("is-busy");
		button.setAttribute("aria-busy", "true");
		const spinner = document.createElement("span");
		spinner.className = "spinner";
		spinner.setAttribute("aria-hidden", "true");
		const icon = button.querySelector(".bar-action-icon");
		const text = button.querySelector(".bar-action-text");
		if (icon && text) {
			text.style.width = text.offsetWidth + "px";
			button.dataset.title = button.title;
			button.title = form.dataset.busy;
			icon.replaceChildren(spinner);
			text.textContent = form.dataset.busy;
		} else if (button.classList.contains("button-icon")) {
			button.dataset.title = button.title;
			button.title = form.dataset.busy;
			button.replaceChildren(spinner);
		} else {
			button.replaceChildren(spinner, form.dataset.busy);
		}
	});
}
window.addEventListener("pageshow", (event) => {
	if (!event.persisted) {
		return;
	}
	for (const button of document.querySelectorAll("form[data-busy] button.is-busy")) {
		button.innerHTML = button.dataset.label;
		if (button.dataset.title) {
			button.title = button.dataset.title;
		}
		button.style.minWidth = "";
		button.disabled = false;
		button.classList.remove("is-busy");
		button.removeAttribute("aria-busy");
	}
});

const pickerMonths = ["Styczeń", "Luty", "Marzec", "Kwiecień", "Maj", "Czerwiec", "Lipiec", "Sierpień", "Wrzesień", "Październik", "Listopad", "Grudzień"];
const parseDay = (text) => {
	const [year, month, day] = text.split("-").map(Number);
	return new Date(year, month - 1, day);
};
const isoDay = (date) => date.getFullYear() + "-" + String(date.getMonth() + 1).padStart(2, "0") + "-" + String(date.getDate()).padStart(2, "0");
const dayLabel = (date) => date.getDate() + "." + (date.getMonth() + 1) + "." + date.getFullYear();

const datePicker = (input) => {
	const form = input.form;
	const radio = input.dataset.pickerRadio ? document.getElementById(input.dataset.pickerRadio) : null;
	const first = parseDay(input.min);
	const last = parseDay(input.max);
	const today = input.dataset.today ? parseDay(input.dataset.today) : null;
	const rangeStart = input.dataset.rangeStart ? parseDay(input.dataset.rangeStart) : null;
	const rangeEnd = input.dataset.rangeEnd ? parseDay(input.dataset.rangeEnd) : null;
	let chosen = input.value ? parseDay(input.value) : input.hasAttribute("data-picker-stay") ? last : first;
	const previous = form.querySelector('input[name="period"]:checked');
	let shown = new Date(chosen.getFullYear(), chosen.getMonth(), 1);
	let hover = null;

	const element = (tag, className, text) => {
		const node = document.createElement(tag);
		node.className = className;
		if (text !== undefined) {
			node.textContent = text;
		}
		return node;
	};

	const button = element("button", "until-button");
	button.type = "button";
	button.setAttribute("aria-haspopup", "dialog");
	button.setAttribute("aria-expanded", "false");
	button.setAttribute("aria-label", input.getAttribute("aria-label") + ": " + (input.dataset.datePicker || "nie wybrano"));
	button.innerHTML = '<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" aria-hidden="true" focusable="false"><rect x="3" y="4" width="18" height="17" rx="2"/><path d="M3 9h18M8 2v4M16 2v4"/></svg><span></span>';
	button.querySelector("span").textContent = input.dataset.datePicker || "wybierz datę";
	button.classList.toggle("is-empty", !input.dataset.datePicker);

	const pop = element("div", "until-pop");
	pop.hidden = true;
	pop.setAttribute("role", "dialog");
	pop.setAttribute("aria-label", input.getAttribute("aria-label"));

	input.hidden = true;
	input.after(button, pop);

	const paint = () => {
		const point = hover || chosen;
		const from = rangeStart || point;
		const to = rangeEnd || point;
		for (const day of pop.querySelectorAll(".until-day[data-date]")) {
			const date = parseDay(day.dataset.date);
			day.classList.toggle("is-range", date >= from && date <= to);
			day.classList.toggle("is-start", date.getTime() === from.getTime());
			day.classList.toggle("is-end", date.getTime() === to.getTime());
			day.classList.toggle("is-chosen", date.getTime() === point.getTime());
		}
	};

	const render = (focus) => {
		pop.replaceChildren();

		const firstMonth = new Date(first.getFullYear(), first.getMonth(), 1);
		const lastMonth = new Date(last.getFullYear(), last.getMonth(), 1);
		const head = element("div", "until-head");
		const navs = [
			["«", "Rok wcześniej", -12],
			["‹", "Poprzedni miesiąc", -1],
			["›", "Następny miesiąc", 1],
			["»", "Rok później", 12],
		].map(([text, name, months], index) => {
			const nav = element("button", "until-nav", text);
			nav.type = "button";
			nav.setAttribute("aria-label", name);
			const target = new Date(shown.getFullYear(), shown.getMonth() + months, 1);
			nav.disabled = months < 0 ? shown <= firstMonth : shown >= lastMonth;
			nav.addEventListener("click", () => {
				shown = target < firstMonth ? firstMonth : target > lastMonth ? lastMonth : target;
				render();
				const again = pop.querySelectorAll(".until-nav")[index];
				(again.disabled ? pop.querySelector(".until-day:not(:disabled)") : again)?.focus({ preventScroll: true });
			});
			return nav;
		});
		head.append(navs[0], navs[1], element("span", "until-title", pickerMonths[shown.getMonth()] + " " + shown.getFullYear()), navs[2], navs[3]);

		const weekdays = element("div", "until-weekdays");
		for (const name of ["Pn", "Wt", "Śr", "Cz", "Pt", "So", "Nd"]) {
			weekdays.append(element("span", "", name));
		}

		const grid = element("div", "until-grid");
		for (let i = 0; i < (shown.getDay() + 6) % 7; i++) {
			grid.append(element("span", ""));
		}
		for (let date = new Date(shown); date.getMonth() === shown.getMonth(); date.setDate(date.getDate() + 1)) {
			const day = element("button", "until-day", String(date.getDate()));
			day.type = "button";
			day.dataset.date = isoDay(date);
			day.disabled = date < first || date > last;
			day.classList.toggle("is-today", today !== null && date.getTime() === today.getTime());
			day.setAttribute("aria-label", dayLabel(date));
			grid.append(day);
		}

		pop.append(head, weekdays, grid);
		if (input.dataset.pickerNote) {
			pop.append(element("p", "until-foot", input.dataset.pickerNote));
		}
		paint();

		if (focus) {
			(pop.querySelector('.until-day[data-date="' + isoDay(focus) + '"]:not(:disabled)') || pop.querySelector(".until-day:not(:disabled)"))?.focus({ preventScroll: true });
		}
	};

	const open = () => {
		for (const other of document.querySelectorAll(".until-pop")) {
			if (other !== pop && !other.hidden) {
				other.dispatchEvent(new Event("close"));
			}
		}
		shown = new Date(chosen.getFullYear(), chosen.getMonth(), 1);
		pop.hidden = false;
		button.setAttribute("aria-expanded", "true");
		render(chosen);
	};

	const close = (focusButton) => {
		if (pop.hidden) {
			return;
		}
		pop.hidden = true;
		hover = null;
		button.setAttribute("aria-expanded", "false");
		if (radio && previous) {
			previous.checked = true;
		}
		if (focusButton) {
			button.focus();
		}
	};

	const pick = (date) => {
		input.value = isoDay(date);
		if (input.hasAttribute("data-picker-stay")) {
			chosen = date;
			input.dataset.datePicker = dayLabel(date);
			button.querySelector("span").textContent = dayLabel(date);
			button.classList.remove("is-empty");
			button.setAttribute("aria-label", input.getAttribute("aria-label") + ": " + dayLabel(date));
			close(true);
			input.dispatchEvent(new Event("change", { bubbles: true }));
			return;
		}
		if (radio) {
			radio.checked = true;
		}
		try {
			sessionStorage.setItem("autosubmit-focus", radio ? radio.id : input.id);
		} catch {}
		form.submit();
	};

	pop.addEventListener("close", () => close(false));
	button.addEventListener("click", () => (pop.hidden ? open() : close(true)));
	radio?.addEventListener("change", open);

	pop.addEventListener("click", (event) => {
		const day = event.target.closest(".until-day");
		if (day && !day.disabled) {
			pick(parseDay(day.dataset.date));
		}
	});
	pop.addEventListener("focusin", (event) => {
		const day = event.target.closest(".until-day");
		if (day && !day.disabled) {
			hover = parseDay(day.dataset.date);
			paint();
		}
	});
	pop.addEventListener("mouseover", (event) => {
		const day = event.target.closest(".until-day");
		hover = day && !day.disabled ? parseDay(day.dataset.date) : null;
		paint();
	});
	pop.addEventListener("mouseleave", () => {
		hover = null;
		paint();
	});
	pop.addEventListener("keydown", (event) => {
		if (event.key === "Escape") {
			event.stopPropagation();
			close(true);
			return;
		}

		const steps = { ArrowLeft: -1, ArrowRight: 1, ArrowUp: -7, ArrowDown: 7 };
		const day = event.target.closest(".until-day");
		if (!day || !(event.key in steps)) {
			return;
		}
		event.preventDefault();
		const date = parseDay(day.dataset.date);
		date.setDate(date.getDate() + steps[event.key]);
		if (date < first || date > last) {
			return;
		}
		if (date.getMonth() !== shown.getMonth() || date.getFullYear() !== shown.getFullYear()) {
			shown = new Date(date.getFullYear(), date.getMonth(), 1);
			render(date);
			return;
		}
		pop.querySelector('.until-day[data-date="' + isoDay(date) + '"]').focus({ preventScroll: true });
	});

	document.addEventListener("click", (event) => {
		const path = event.composedPath();
		if (!pop.hidden && !path.includes(pop) && !path.includes(button) && !(radio && path.includes(radio.closest("label")))) {
			close(false);
		}
	});
};

for (const input of document.querySelectorAll("[data-date-picker]")) {
	datePicker(input);
}

try {
	const id = sessionStorage.getItem("autosubmit-focus");
	sessionStorage.removeItem("autosubmit-focus");
	document.getElementById(id ?? "")?.focus();
} catch {}

const amount = document.getElementById("amount");
const chips = document.querySelectorAll(".chip[data-amount]");
if (amount && chips.length > 0) {
	const sync = () => {
		const value = amount.value.trim();
		for (const chip of chips) {
			chip.setAttribute("aria-pressed", String(chip.dataset.amount === value));
		}
	};

	for (const chip of chips) {
		chip.addEventListener("click", () => {
			amount.value = chip.getAttribute("aria-pressed") === "true" ? "" : chip.dataset.amount;
			sync();
		});
	}
	amount.addEventListener("input", sync);
}

const seriesForm = document.querySelector(".panel-form");
if (seriesForm) {
	const content = seriesForm.querySelector("#content");
	const time = seriesForm.querySelector("#time");
	const outsideBox = seriesForm.querySelector('input[name="outside"]');
	const deceasedBox = seriesForm.querySelector('input[name="deceased"]');
	const gregorianBox = seriesForm.querySelector('input[name="gregorian"]');
	const boxes = [outsideBox, deceasedBox, gregorianBox];
	const isNew = seriesForm.hasAttribute("data-new");
	const locked = seriesForm.querySelector('input[type="hidden"][name="series"]') !== null;
	const radios = [...seriesForm.querySelectorAll('.series-option input[name="series"]')];
	const none = document.getElementById("series-none");
	const step = document.getElementById("series-step");
	const contentHint = document.getElementById("content-series-hint");
	const newHint = document.getElementById("series-new-hint");
	const paid = document.getElementById("series-paid");
	const amountRow = document.getElementById("amount-row");
	const acceptedField = document.getElementById("accepted-field");
	const once = document.getElementById("amount-once");
	const amountHint = document.getElementById("amount-hint");
	const amountLabel = seriesForm.querySelector('label[for="amount"]');
	const sharedHint = document.getElementById("shared-hint");
	let typed = content.readOnly ? "" : content.value;
	let flags = content.readOnly ? [false, false, false] : boxes.map((box) => box.checked);

	const shortDate = (date) => {
		const [, month, day] = date.split("-");
		return Number(day) + "." + Number(month);
	};
	const clock = (value) => value.replace(/^0/, "");
	const chosenDay = () => seriesForm.querySelector('input[name="day"]:checked')?.value ?? "";
	const selected = () => radios.find((radio) => radio.checked && radio.value !== "");
	const stepOf = (radio) => radio.nextElementSibling.querySelector(".series-step-big").textContent;

	const optionState = (radio, day) => {
		const days = radio.dataset.days ? radio.dataset.days.split(",") : [];
		const next = radio.dataset.next;
		const step = days.filter((date) => date < day).length + 1;
		if (!day) {
			return next
				? { step: days.length + 1, meta: "następna: " + shortDate(next) + " · " + clock(radio.dataset.time) }
				: { step: days.length, meta: "ma już 30 Mszy", disabled: true, hidden: true };
		}
		if (days.includes(day)) {
			return { step, meta: "już dodana na ten dzień", disabled: true, hidden: true };
		}
		if (day < radio.dataset.first) {
			return { step: 0, meta: "", disabled: true, hidden: true };
		}
		if (!next) {
			return { step: days.length, meta: "ma już 30 Mszy", disabled: true, hidden: true };
		}
		if (day === next) {
			return { step, meta: "na ten dzień · " + clock(radio.dataset.time), kind: "due" };
		}
		if (day > next) {
			return { step, meta: "zaległa od " + shortDate(next), kind: "late" };
		}
		return { step, meta: "uzupełnia przerwę w serii", kind: "gap" };
	};

	const seriesMore = seriesForm.querySelector("[data-series-more]");
	const seriesSearch = seriesMore ? seriesMore.querySelector("[data-series-search]") : null;
	let showAllSeries = false;
	if (seriesMore) {
		seriesMore.querySelector("[data-series-more-toggle]").addEventListener("click", () => {
			showAllSeries = !showAllSeries;
			refreshOptions();
		});
		seriesSearch.addEventListener("input", () => refreshOptions());
		noEnter(seriesSearch);
	}

	// Many series: the ones due on the chosen day (or late) come first, the rest wait behind a button and a search.
	const refreshOptions = () => {
		const day = chosenDay();
		const series = radios.filter((radio) => radio.value !== "");
		const grouped = seriesMore !== null && series.length > 5;
		const query = grouped ? fold(seriesSearch.value.trim()) : "";
		const states = series.map((radio) => optionState(radio, day));
		const urgent = series.filter((radio, i) => !states[i].hidden && (radio.checked || states[i].kind === "due" || states[i].kind === "late"));
		let fallback = urgent.length === 0 ? 5 : 0;
		let rest = 0;
		series.forEach((radio, i) => {
			const state = states[i];
			const option = radio.closest(".series-option");
			const label = radio.nextElementSibling;
			let visible = !state.hidden;
			const first = urgent.includes(radio);
			if (visible && grouped && !first) {
				if (fallback > 0) {
					fallback--;
				} else {
					rest++;
					visible = query ? fold(radio.dataset.content).includes(query) : showAllSeries;
				}
			}
			option.hidden = !visible;
			option.style.order = first ? "0" : "2";
			radio.disabled = Boolean(state.disabled);
			if (radio.disabled && radio.checked) {
				radio.checked = false;
				none.checked = true;
			}
			label.querySelector(".series-step-big").textContent = state.step ? state.step + "/30" : "";
			const meta = label.querySelector(".series-meta");
			meta.textContent = state.meta;
			meta.className = "series-meta" + (state.kind ? " is-" + state.kind : "");
		});
		if (seriesMore) {
			seriesMore.hidden = !grouped || rest === 0;
			seriesMore.style.order = "1";
			seriesMore.querySelector("[data-series-more-count]").textContent = rest;
			seriesMore.querySelector("[data-series-more-toggle]").firstChild.textContent = showAllSeries ? "Ukryj pozostałe (" : "Pokaż pozostałe (";
			none.closest(".series-option").style.order = "3";
		}
	};

	const showPaid = (series) => {
		if (series.dataset.paid) {
			const strong = document.createElement("strong");
			strong.textContent = series.dataset.paid;
			paid.replaceChildren("Ofiara za całą serię: ", strong, " – wpisana przy 1/30.");
		} else {
			paid.textContent = "Ofiara za tę serię nie została wpisana – wpisz ją przy 1/30.";
		}
	};

	const applySeries = (moveTime) => {
		if (locked) {
			return;
		}
		const series = selected();
		if (series) {
			if (!content.readOnly) {
				typed = content.value;
				flags = boxes.map((box) => box.checked);
			}
			content.value = series.dataset.content;
			content.readOnly = true;
			outsideBox.checked = series.dataset.outside === "1";
			deceasedBox.checked = true;
			gregorianBox.checked = true;
			showPaid(series);
			if (moveTime && series.dataset.time && time.querySelector('option[value="' + series.dataset.time + '"]')) {
				time.value = series.dataset.time;
				time.dispatchEvent(new Event("change", { bubbles: true }));
			}
		} else if (content.readOnly) {
			content.readOnly = false;
			content.value = typed;
			boxes.forEach((box, i) => {
				box.checked = flags[i];
			});
		}

		const starts = isNew && !series && gregorianBox.checked;
		for (const box of boxes) {
			box.disabled = Boolean(series);
		}
		const funeralBox = document.getElementById("funeral-box");
		if (funeralBox) {
			funeralBox.disabled = Boolean(series);
			document.getElementById("funeral-fields").disabled = Boolean(series);
		}
		contentHint.hidden = !series;
		paid.hidden = !series;
		if (acceptedField) {
			acceptedField.hidden = Boolean(series);
		}
		amountRow.hidden = Boolean(series);
		amountHint.hidden = Boolean(series);
		once.hidden = !starts;
		if (newHint) {
			newHint.hidden = !starts;
		}
		amountLabel.textContent = starts ? amountLabel.dataset.seriesLabel : "Wpłata";
		step.hidden = !series && !starts;
		step.textContent = series ? "gregoriańska " + stepOf(series) : "gregoriańska 1/30";
	};

	const refreshShared = () => {
		const mass = document.querySelector("#d-" + chosenDay() + ' .mass[data-time="' + time.value + '"]');
		let others = 0;
		let gregorians = 0;
		if (mass) {
			others = Number(mass.dataset.count);
			gregorians = Number(mass.dataset.gregorian);
			const editing = mass.querySelector(".intentions:not(.outside) .intention.is-editing");
			if (editing) {
				others--;
				if (editing.classList.contains("is-gregorian")) {
					gregorians--;
				}
			}
		}
		const gregorianForm = locked || Boolean(selected()) || gregorianBox.checked;
		sharedHint.hidden = outsideBox.checked || !(others > 0 && (gregorianForm || gregorians > 0));
	};

	seriesForm.addEventListener("change", (event) => {
		const name = event.target.name;
		if (name === "day" && radios.length > 0) {
			refreshOptions();
			applySeries(false);
		}
		if (name === "series") {
			applySeries(true);
		}
		if (name === "gregorian") {
			applySeries(false);
		}
		refreshShared();
	});
	if (seriesMore && radios.length > 0) {
		refreshOptions();
	}
}

const updateProgress = document.querySelector("[data-update-progress]");
if (updateProgress) {
	const bar = updateProgress.querySelector(".update-bar");
	const fill = updateProgress.querySelector(".update-bar-fill");
	const label = updateProgress.querySelector(".update-label");
	const failed = updateProgress.querySelector(".update-failed");
	const note = updateProgress.querySelector(".update-note");
	const error = updateProgress.querySelector("[data-update-error]");

	const show = (status) => {
		fill.style.width = status.percent + "%";
		bar.setAttribute("aria-valuenow", String(status.percent));
		label.textContent = status.label;
		for (const step of status.steps) {
			const item = updateProgress.querySelector('[data-step="' + step.stage + '"]');
			if (item) {
				item.className = "is-" + step.state;
			}
		}
		failed.hidden = !status.failed;
		note.hidden = status.failed;
		error.textContent = status.error;
	};

	const poll = () => {
		fetch(updateProgress.dataset.updateProgress, { cache: "no-store" })
			.then((response) => response.json())
			.then((status) => {
				show(status);
				if (!status.failed && status.stage !== "") {
					setTimeout(poll, 500);
				}
			})
			.catch(() => setTimeout(poll, 1500));
	};

	if (failed.hidden) {
		setTimeout(poll, 500);
	}
}

const boldField = document.querySelector("[data-bold]");
if (boldField) {
	const content = document.getElementById("content");
	const button = document.querySelector("[data-bold-toggle]");
	const preview = document.querySelector("[data-bold-preview]");
	const shown = preview.querySelector("span");
	const isSpace = (char) => /\s/.test(char);

	let text = [...content.value];
	let flags = text.map(() => false);
	for (const range of boldField.value.split(",")) {
		const [from, to] = range.split("-").map(Number);
		for (let i = from; i < to && i < flags.length; i++) {
			flags[i] = true;
		}
	}

	const draw = () => {
		button.disabled = content.readOnly;
		preview.hidden = content.readOnly || !flags.includes(true);
		shown.replaceChildren();
		for (let start = 0; start < text.length; ) {
			let end = start;
			while (end < text.length && flags[end] === flags[start]) {
				end++;
			}
			const part = document.createElement(flags[start] ? "strong" : "span");
			part.textContent = text.slice(start, end).join("");
			shown.append(part);
			start = end;
		}
	};

	const store = () => {
		const ranges = [];
		flags.forEach((bold, i) => {
			if (bold && !flags[i - 1]) {
				ranges.push([i, i + 1]);
			} else if (bold) {
				ranges[ranges.length - 1][1] = i + 1;
			}
		});
		const value = ranges.map((range) => range.join("-")).join(",");
		if (value !== boldField.value) {
			boldField.value = value;
			boldField.dispatchEvent(new Event("change", { bubbles: true }));
		}
	};

	const sync = () => {
		if (!content.readOnly) {
			const next = [...content.value];
			const shorter = Math.min(text.length, next.length);
			let head = 0;
			while (head < shorter && text[head] === next[head]) {
				head++;
			}
			let tail = 0;
			while (tail < shorter - head && text[text.length - 1 - tail] === next[next.length - 1 - tail]) {
				tail++;
			}
			const replaced = flags.slice(head, text.length - tail);
			const inside = replaced.length > 0
				? replaced.every(Boolean)
				: head > 0 && flags[head - 1] && flags[head] === true;
			const middle = next.slice(head, next.length - tail).map(() => inside);
			flags = [...flags.slice(0, head), ...middle, ...flags.slice(text.length - tail)];
			text = next;
			store();
		}
		draw();
	};

	const toggle = () => {
		if (content.readOnly) {
			return;
		}
		sync();
		let start = [...content.value.slice(0, content.selectionStart)].length;
		let end = [...content.value.slice(0, content.selectionEnd)].length;
		if (start === end) {
			while (start > 0 && !isSpace(text[start - 1])) {
				start--;
			}
			while (end < text.length && !isSpace(text[end])) {
				end++;
			}
		}
		while (start < end && isSpace(text[start])) {
			start++;
		}
		while (end > start && isSpace(text[end - 1])) {
			end--;
		}
		if (start === end) {
			return;
		}
		const on = !flags.slice(start, end).every(Boolean);
		flags = flags.map((bold, i) => (i >= start && i < end ? on : bold));
		store();
		draw();
	};

	button.addEventListener("mousedown", (event) => event.preventDefault());
	button.addEventListener("click", () => {
		toggle();
		content.focus();
	});
	content.addEventListener("keydown", (event) => {
		if ((event.ctrlKey || event.metaKey) && !event.altKey && event.key.toLowerCase() === "b") {
			event.preventDefault();
			toggle();
		}
	});
	content.addEventListener("input", sync);
	content.form.addEventListener("change", (event) => {
		if (event.target !== boldField) {
			setTimeout(sync, 0);
		}
	});
	draw();
}

const funeralBox = document.getElementById("funeral-box");
if (funeralBox) {
	const fields = document.getElementById("funeral-fields");
	const panel = funeralBox.form;
	const content = panel.querySelector("#content");
	const deceasedBox = panel.querySelector('input[name="deceased"]');
	const newFields = document.getElementById("deceased-new-fields");
	const newName = document.getElementById("deceased_name");
	const radios = [...fields.querySelectorAll('input[name="deceased_id"]')];
	let filled = "";

	const chosen = () => radios.find((radio) => radio.checked);
	const prefill = () => {
		const radio = chosen();
		if (!funeralBox.checked || !radio || content.readOnly) {
			return;
		}
		const name = radio.value === "new" ? newName.value.trim() : radio.dataset.name;
		if (!name) {
			return;
		}
		if (content.value.trim() === "" || content.value === filled) {
			content.value = "+ " + name;
			filled = content.value;
			content.dispatchEvent(new Event("input", { bubbles: true }));
		}
	};
	const pools = [...fields.querySelectorAll("[data-pool-for]")];
	const sync = () => {
		fields.hidden = !funeralBox.checked;
		const radio = chosen();
		newFields.hidden = !(radio && radio.value === "new");
		for (const pool of pools) {
			const active = Boolean(radio) && pool.dataset.poolFor === radio.value;
			pool.hidden = !active;
			pool.disabled = !active;
		}
		if (funeralBox.checked && deceasedBox && !deceasedBox.disabled) {
			deceasedBox.checked = true;
		}
	};
	for (const option of fields.querySelectorAll('.pool-choice input[name="order"]')) {
		option.addEventListener("change", () => {
			if (!option.checked || !option.value) {
				return;
			}
			const set = (selector, value) => {
				const input = panel.querySelector(selector);
				if (input && value !== undefined) {
					input.value = value;
					input.dispatchEvent(new Event("input", { bubbles: true }));
					input.dispatchEvent(new Event("change", { bubbles: true }));
				}
			};
			set("#ordered_by", option.dataset.orderedBy);
			set("#amount", option.dataset.amount);
			if (option.dataset.accepted) {
				set("#accepted", option.dataset.accepted);
			}
		});
	}

	funeralBox.addEventListener("change", () => {
		sync();
		prefill();
	});
	for (const radio of radios) {
		radio.addEventListener("change", () => {
			sync();
			prefill();
			if (radio.value === "new") {
				newName.focus();
			}
		});
	}
	newName.addEventListener("input", prefill);
	sync();
}

const kindsForm = document.querySelector(".panel-form");
if (kindsForm && kindsForm.querySelector("#funeral-sub, #gregorian-sub")) {
	const deceased = kindsForm.querySelector('input[name="deceased"]');
	const funeral = kindsForm.querySelector('input[name="funeral"]');
	const gregorian = kindsForm.querySelector('input[name="gregorian"]');
	const funeralSub = kindsForm.querySelector("#funeral-sub");
	const gregorianSub = kindsForm.querySelector("#gregorian-sub");
	const seriesChosen = () => kindsForm.querySelector('.series-option input[name="series"]:checked:not([value=""])') !== null;

	const refreshKinds = () => {
		if (funeralSub) {
			funeralSub.hidden = !(deceased?.checked || funeral?.checked);
		}
		if (gregorianSub) {
			gregorianSub.hidden = !(gregorian?.checked || seriesChosen());
		}
	};

	kindsForm.addEventListener("change", (event) => {
		if (event.target === deceased && !deceased.checked && funeral?.checked && !funeral.disabled) {
			funeral.checked = false;
			funeral.dispatchEvent(new Event("change", { bubbles: true }));
		}
		refreshKinds();
	});
	refreshKinds();
}

const formatGrosze = (grosze) => {
	const zl = Math.floor(grosze / 100);
	const rest = grosze % 100;
	const whole = String(zl).replace(/\B(?=(\d{3})+(?!\d))/g, "\u00a0");
	return (rest ? whole + "," + String(rest).padStart(2, "0") : whole) + "\u00a0zł";
};

for (const pool of document.querySelectorAll("[data-pool]")) {
	const boxes = [...pool.querySelectorAll('input[name="order"]')];
	const summary = pool.querySelector("[data-pool-sum]");
	const empty = summary.textContent;
	const update = () => {
		const chosen = boxes.filter((box) => box.checked);
		if (chosen.length === 0) {
			summary.textContent = empty;
			return;
		}
		const total = chosen.reduce((sum, box) => sum + Number(box.dataset.amount || 0), 0);
		summary.innerHTML = "";
		const count = document.createElement("strong");
		count.textContent = "Zaznaczono " + chosen.length;
		summary.append(count, " · razem ");
		const sum = document.createElement("strong");
		sum.textContent = formatGrosze(total);
		summary.append(sum);
	};
	for (const box of boxes) {
		box.addEventListener("change", update);
	}
	pool.querySelector("tbody").addEventListener("click", (event) => {
		if (event.target.closest("a, button, input, summary, details")) {
			return;
		}
		if (pool.querySelector("details[data-menu][open]")) {
			return;
		}
		const box = event.target.closest("tr")?.querySelector('input[name="order"]');
		if (!box) {
			return;
		}
		box.checked = !box.checked;
		box.dispatchEvent(new Event("change", { bubbles: true }));
	});
	update();
}

for (const form of document.querySelectorAll("[data-orders]")) {
	const rows = form.querySelector("[data-orders-rows]");
	const count = form.querySelector("[data-orders-count]");
	const ordersWord = (n) => {
		if (n === 1) {
			return "zamówienie";
		}
		const tens = n % 100;
		return n % 10 >= 2 && n % 10 <= 4 && (tens < 12 || tens > 14) ? "zamówienia" : "zamówień";
	};
	const recount = () => {
		let filled = 0;
		rows.querySelectorAll("tr").forEach((row, i) => {
			const number = i + 1;
			row.querySelector(".orders-nr").textContent = number + ".";
			row.querySelector('input[name="ordered_by"]').setAttribute("aria-label", "Od kogo, wiersz " + number);
			row.querySelector('input[name="amount"]').setAttribute("aria-label", "Ofiara, wiersz " + number);
			if (row.querySelector('input[name="ordered_by"]').value.trim() !== "") {
				filled++;
			}
		});
		if (count) {
			count.textContent = filled === 0 ? "Nie wpisano jeszcze żadnego zamówienia." : "Wpisano " + filled + " " + ordersWord(filled) + ".";
		}
	};
	form.addEventListener("input", recount);
	const addRow = () => {
		const last = rows.lastElementChild;
		const row = last.cloneNode(true);
		for (const input of row.querySelectorAll("input")) {
			input.value = "";
			input.classList.remove("is-invalid");
			input.removeAttribute("autofocus");
		}
		for (const error of row.querySelectorAll(".field-error")) {
			error.remove();
		}
		rows.append(row);
		recount();
		return row;
	};
	form.querySelector("[data-orders-add]").addEventListener("click", () => {
		addRow().querySelector('input[name="ordered_by"]').focus();
	});
	form.addEventListener("keydown", (event) => {
		if (event.key !== "Enter" || !(event.target instanceof HTMLInputElement) || !rows.contains(event.target)) {
			return;
		}
		event.preventDefault();
		const row = event.target.closest("tr");
		if (event.target.name === "ordered_by") {
			row.querySelector('input[name="amount"]').focus();
			return;
		}
		const next = row.nextElementSibling || addRow();
		next.querySelector('input[name="ordered_by"]').focus();
	});
}

// Switch the colours in place: no reload, so a half-written intention stays in the panel.
const themeSwitch = document.querySelector("[data-theme-switch]");
const closeThemes = () => {
	if (!themeSwitch || !themeSwitch.classList.contains("is-open")) {
		return false;
	}
	themeSwitch.classList.remove("is-open");
	themeSwitch.querySelector('[aria-pressed="true"]').setAttribute("aria-expanded", "false");
	return true;
};
if (themeSwitch) {
	document.addEventListener("click", (event) => {
		if (!themeSwitch.contains(event.target)) {
			closeThemes();
		}
	});
	themeSwitch.addEventListener("submit", (event) => {
		const button = event.submitter;
		if (!button) {
			return;
		}
		event.preventDefault();
		if (button.getAttribute("aria-pressed") === "true") {
			const open = themeSwitch.classList.toggle("is-open");
			button.setAttribute("aria-expanded", String(open));
			return;
		}
		const data = new URLSearchParams(new FormData(themeSwitch, button));
		fetch(themeSwitch.action, { method: "POST", body: data, redirect: "manual" }).then(() => {
			const old = document.getElementById("theme-css");
			const link = old.cloneNode();
			link.removeAttribute("id");
			link.href = "/theme.css?" + Date.now();
			link.addEventListener("load", () => {
				old.remove();
				link.id = "theme-css";
			});
			link.addEventListener("error", () => location.reload());
			old.after(link);
			themeSwitch.querySelectorAll(".theme-swatch").forEach((swatch) => {
				swatch.setAttribute("aria-pressed", String(swatch === button));
				swatch.removeAttribute("aria-expanded");
			});
			button.setAttribute("aria-expanded", "false");
			themeSwitch.querySelector(".theme-swatch").before(button);
			themeSwitch.classList.remove("is-open");
		}).catch(() => {});
	});
}

const kindFilter = document.querySelector("[data-kind-filter]");
if (kindFilter) {
	const active = new Set();
	const toggles = kindFilter.querySelectorAll("[data-kind]");
	const clear = kindFilter.querySelector("[data-kind-clear]");
	const count = kindFilter.querySelector("[data-kind-count]");
	const empty = document.querySelector("[data-kind-empty]");
	const rows = document.querySelectorAll(".week .intention");

	const apply = () => {
		const on = active.size > 0;
		let shown = 0;
		let total = 0;
		rows.forEach((row) => {
			const placeholder = row.querySelector(".placeholder") !== null;
			const kinds = (row.dataset.kinds || "").split(" ");
			const match = !on || (!placeholder && kinds.some((kind) => active.has(kind)));
			row.classList.toggle("is-filtered", !match);
			if (!placeholder) {
				total++;
				if (match) {
					shown++;
				}
			}
		});
		document.querySelectorAll(".week .mass").forEach((mass) => {
			mass.classList.toggle("is-filtered", on && !mass.querySelector(".intention:not(.is-filtered)"));
		});
		document.querySelectorAll(".week .day").forEach((day) => {
			day.classList.toggle("is-filtered", on && !day.querySelector(".mass:not(.is-filtered)"));
		});
		toggles.forEach((toggle) => {
			toggle.setAttribute("aria-pressed", active.has(toggle.dataset.kind) ? "true" : "false");
		});
		clear.hidden = !on;
		count.textContent = on ? "Pokazano " + shown + " z " + total + " intencji" : "";
		empty.hidden = !on || shown > 0;
	};

	toggles.forEach((toggle) => {
		toggle.addEventListener("click", () => {
			const kind = toggle.dataset.kind;
			if (active.has(kind)) {
				active.delete(kind);
			} else {
				active.add(kind);
			}
			apply();
		});
	});
	clear.addEventListener("click", () => {
		active.clear();
		apply();
		toggles[0].focus();
	});
}

const deceasedSearch = document.querySelector("[data-deceased-search]");
if (deceasedSearch) {
	const options = [...document.querySelectorAll(".deceased-options .series-option[data-search]")];
	const groups = [...document.querySelectorAll("[data-deceased-group]")];
	const nothing = document.querySelector("[data-deceased-none]");
	const highlight = (name, query) => {
		const text = name.dataset.text ?? name.textContent;
		name.dataset.text = text;
		const at = query ? fold(text).indexOf(query) : -1;
		if (at < 0) {
			name.textContent = text;
			return;
		}
		const mark = document.createElement("mark");
		mark.textContent = text.slice(at, at + query.length);
		name.replaceChildren(text.slice(0, at), mark, text.slice(at + query.length));
	};
	const filterDeceased = () => {
		const query = fold(deceasedSearch.value.trim());
		let found = 0;
		for (const option of options) {
			const checked = option.querySelector("input").checked;
			let visible = checked || !option.hasAttribute("data-more");
			if (query) {
				const matches = fold(option.dataset.search).includes(query);
				visible = checked || (matches && found < 8);
				if (matches && !checked) {
					found++;
				}
			}
			option.hidden = !visible;
			highlight(option.querySelector(".series-name"), query);
		}
		for (const group of groups) {
			group.hidden = Boolean(query);
		}
		nothing.hidden = !query || found > 0;
	};
	deceasedSearch.addEventListener("input", filterDeceased);
	deceasedSearch.addEventListener("keydown", (event) => {
		if (event.key !== "Enter") {
			return;
		}
		event.preventDefault();
		const visible = options.filter((option) => !option.hidden && !option.querySelector("input").checked);
		if (visible.length === 1) {
			visible[0].querySelector("input").click();
		}
	});
	filterDeceased();
}

for (const form of document.querySelectorAll('form[method="post"]')) {
	form.addEventListener("submit", (event) => {
		if (event.defaultPrevented) {
			return;
		}
		if (form.dataset.sending) {
			event.preventDefault();
			return;
		}
		form.dataset.sending = "1";
		form.classList.add("is-sending");
		setTimeout(() => {
			delete form.dataset.sending;
			form.classList.remove("is-sending");
		}, 5000);
	});
}

window.addEventListener("pageshow", () => {
	for (const form of document.querySelectorAll("form[data-sending]")) {
		delete form.dataset.sending;
		form.classList.remove("is-sending");
	}
});
