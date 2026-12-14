// Shows the page's line naming `lym view open` once a refresh fails, and hides it again once one succeeds,
// so a page whose server ended says so.
// Adds the finding rows of an answer form, and holds a panel's refresh while a form of it holds a draft.

// A panel's refresh replaces its markup, so it must not run over what the operator typed or picked.
function holdsDraft(panel) {
  return (
    panel.querySelector(".finding ~ .finding") !== null ||
    [...panel.querySelectorAll("textarea, input[type=text]")].some((field) => field.value !== "") ||
    [...panel.querySelectorAll("select")].some((field) => field.selectedIndex > 0)
  );
}

document.addEventListener("htmx:beforeSwap", (event) => {
  const target = event.detail.target;
  if (target.matches(".panel") && holdsDraft(target)) {
    event.detail.shouldSwap = false;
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

// A form the server took is no draft any more; a refused one stays as typed.
document.addEventListener("htmx:afterRequest", (event) => {
  const form = event.detail.elt;
  if (form.matches("form") && event.detail.xhr.status === 200) {
    form.reset();
    form.querySelectorAll(".finding ~ .finding").forEach((row) => row.remove());
  }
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
