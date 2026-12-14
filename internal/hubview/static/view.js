// Shows the page's line naming `lym view open` once a refresh fails, and hides it again once one succeeds,
// so a page whose server ended says so.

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
