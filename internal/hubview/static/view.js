// Shows the page's line naming `lym view open` once a refresh fails, and hides it again once one succeeds,
// so a page whose server ended says so.
// Adds the finding rows of an answer form, and holds a panel's refresh while a form of it holds a draft.
// Carries the Board panel's forms: its draft hold, its confirm, the slug that follows the title and the slug copy.
// Makes a click anywhere on a Board row its link's click, and closes a row's menu on a click outside it.

// A field holds a draft when it differs from the value, selection or check the form was drawn with.
function fieldHoldsDraft(field) {
  if (field.matches("input[type=checkbox], input[type=radio]")) {
    return field.checked !== field.defaultChecked;
  }
  if (field.matches("select")) {
    const drawn = [...field.options].findIndex((option) => option.defaultSelected);
    return field.selectedIndex !== Math.max(drawn, 0);
  }
  if (field.matches("input[type=hidden], button, fieldset")) {
    return false;
  }
  return field.value !== field.defaultValue;
}

// A panel's refresh replaces its markup, so it must not run over what the operator typed or picked.
// A form drawn from refused text always counts, and the form the request sends is left out.
function holdsDraft(panel, sent) {
  return (
    panel.querySelector(".finding ~ .finding") !== null ||
    [...panel.querySelectorAll("form")].some(
      (form) => form !== sent && (form.matches("[data-draft]") || [...form.elements].some(fieldHoldsDraft)),
    )
  );
}

// A refresh of a panel also waits while a message stays, a menu or a folded text is open or a field has the focus.
function holdsPanel(panel) {
  const focus = document.activeElement;
  return (
    holdsDraft(panel) ||
    panel.querySelector("[data-hold], details.menu[open], details.folded[open]") !== null ||
    (panel.contains(focus) && focus.matches("input, textarea, select"))
  );
}

// Only a request the panel makes itself is held, so the answer to a form or a link always swaps.
document.addEventListener("htmx:beforeSwap", (event) => {
  const target = event.detail.target;
  if (target.matches(".panel") && event.detail.requestConfig.elt === target && holdsPanel(target)) {
    event.detail.shouldSwap = false;
  }
});

// A request that would replace a panel, or a page that holds one, asks first while another form holds a draft.
document.addEventListener("htmx:confirm", (event) => {
  const { elt, target } = event.detail;
  if (!target || elt === target) {
    return;
  }
  const panels = target.matches(".panel") ? [target] : [...target.querySelectorAll(".panel")];
  const sent = elt.closest("form");
  if (!panels.some((panel) => holdsDraft(panel, sent))) {
    return;
  }
  event.preventDefault();
  if (window.confirm("A form holds text that is not sent. Replace it?")) {
    event.detail.issueRequest(true);
  }
});

document.addEventListener("click", (event) => {
  const add = event.target.closest(".add-finding");
  if (!add) {
    return;
  }
  const rows = add.form.querySelectorAll(".finding");
  const row = rows[rows.length - 1].cloneNode(true);
  row.querySelector("textarea").value = "";
  rows[rows.length - 1].after(row);
});

document.addEventListener("click", (event) => {
  const dismiss = event.target.closest(".dismiss");
  if (dismiss) {
    event.preventDefault();
    const message = dismiss.closest("[data-hold]") || dismiss.parentElement;
    (message.closest("tr.hold") || message.closest("p.message") || message).remove();
  }
});

document.addEventListener("click", (event) => {
  const copy = event.target.closest("[data-copy]");
  if (copy) {
    navigator.clipboard.writeText(copy.dataset.copy);
  }
});

// A click that ends a text selection, or that lands on a control of the row, is not the row's own.
document.addEventListener("click", (event) => {
  const row = event.target.closest("tr[data-row]");
  if (row && !event.target.closest("a, button, .actions") && window.getSelection().isCollapsed) {
    row.querySelector("a.row-link").click();
  }
});

document.addEventListener("click", (event) => {
  document.querySelectorAll("details.menu[open]").forEach((menu) => {
    if (!menu.contains(event.target)) {
      menu.open = false;
    }
  });
});

// The slug of a new entry follows its title, in lower case with a dash for each run of other characters,
// cut at the field's length, until the slug is edited by hand.
document.addEventListener("input", (event) => {
  const field = event.target;
  const slug = field.form && field.form.querySelector("input[name=slug][data-follows]");
  if (!slug) {
    return;
  }
  if (field === slug) {
    slug.dataset.edited = "yes";
  } else if (field.name === "title" && !slug.dataset.edited) {
    const words = field.value.toLowerCase().replace(/[^a-z0-9]+/g, "-").replace(/^-+/, "");
    slug.value = words.slice(0, slug.maxLength).replace(/-+$/, "");
  }
});

// Makes the values a form holds now the ones it was drawn with.
function keepValues(form) {
  form.querySelectorAll("input, textarea").forEach((field) => {
    field.defaultValue = field.value;
  });
  form.querySelectorAll("option").forEach((option) => {
    option.defaultSelected = option.selected;
  });
}

// A form the server took is no draft any more; a refused one stays as typed.
// One marked data-keep edits a value in place, so it goes on showing what was sent.
document.addEventListener("htmx:afterRequest", (event) => {
  const form = event.detail.elt;
  if (form.matches("form") && event.detail.xhr.status === 200) {
    if (form.matches("[data-keep]")) {
      keepValues(form);
    } else {
      form.reset();
    }
    form.querySelectorAll(".finding ~ .finding").forEach((row) => row.remove());
  }
});

// A panel refreshes from the URL its frame was drawn with, which would undo a fold or an expansion a link made.
// So a request the panel makes itself keeps the tile's own l, w and h and takes every other parameter from the page.
// A write of the Board panel does the same, so that its answer is the panel as the page shows it now.
document.addEventListener("htmx:configRequest", (event) => {
  if (!event.detail.elt.matches(".panel, [data-page-query]")) {
    return;
  }
  const request = new URL(event.detail.path, location.origin);
  const page = new URLSearchParams(location.search);
  const query = new URLSearchParams();
  for (const name of ["l", "w", "h"]) {
    page.delete(name);
    if (request.searchParams.has(name)) {
      query.set(name, request.searchParams.get(name));
    }
  }
  page.forEach((value, name) => query.append(name, value));
  event.detail.path = request.pathname + "?" + query.toString();
});

function setServerGone(gone) {
  const line = document.getElementById("gone");
  if (line) {
    line.hidden = !gone;
  }
}

document.addEventListener("htmx:sendError", () => setServerGone(true));
document.addEventListener("htmx:responseError", () => setServerGone(true));
document.addEventListener("htmx:afterRequest", (event) => {
  if (event.detail.successful) {
    setServerGone(false);
  }
});
