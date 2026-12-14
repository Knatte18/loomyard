// Reloads a dev-mode page once the files of the server's dev directory change.

const everyMillis = Number(document.currentScript.dataset.every) * 1000;
let seenVersion = null;

async function reloadOnChange() {
  let version;
  try {
    const response = await fetch("/dev/version");
    if (!response.ok) {
      return;
    }
    version = await response.text();
  } catch {
    // The page's own line says that the server does not answer.
    return;
  }
  if (seenVersion !== null && version !== seenVersion) {
    location.reload();
  }
  seenVersion = version;
}

reloadOnChange();
setInterval(reloadOnChange, everyMillis);
