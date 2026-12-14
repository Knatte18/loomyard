// Replaces this page with the one its lym-next meta tag names, now that the cookie is set.
location.replace(document.querySelector('meta[name="lym-next"]').content);
