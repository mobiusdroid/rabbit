const monthSelect = document.querySelector("#month-form select");
const categorySelect = document.getElementById("expense-category");

/**
 * Fetches url with the supplied options and refreshes the results and category options
 * to preserve scroll position and drafts. Calls fallback if the response is unusable.
 * Returns a promise that resolves when the update or fallback finishes.
 */
async function updateInPlace(url, options, fallback) {
    let page;
    try {
        const response = await fetch(url, options);
        if (response.ok || response.status === 422) {
            page = new DOMParser().parseFromString(await response.text(), "text/html");
        }
    } catch {
        // A failed fetch or body read uses the same fallback as an incomplete page.
    }
    // The response body may already have finished downloading when the user changes rows.
    if (options.signal?.aborted) {
        return;
    }
    const results = page?.getElementById("results");
    const categoryOptions = page?.getElementById("expense-category")?.options;
    const sections = document.querySelectorAll("#results > section[id]");
    if (!results || !categoryOptions || [...sections].some(({ id }) => !results.querySelector(`#${id}`))) {
        return fallback();
    }
    document.getElementById("results").replaceWith(results);
    // Only the options, so a renamed category shows up without losing the choice made here.
    const chosen = categorySelect.value;
    categorySelect.replaceChildren(...categoryOptions);
    categorySelect.value = chosen;
    const row = results.querySelector(new URL(url).hash);
    const target = row?.querySelector("[aria-invalid]") ?? row?.querySelector("[name=name]") ?? row?.querySelector("a");
    target?.focus();
}

let pendingRead;
let saving = false;

/** Blocks competing saves while busy is true and restores the controls when false. */
function setSaving(busy) {
    saving = busy;
    for (const button of document.querySelectorAll('form[method="POST"] button[type="submit"]')) {
        button.disabled = busy;
    }
    monthSelect.disabled = busy;
}

// History can restore a page with a pending navigation's selection and disabled buttons.
window.addEventListener("pageshow", () => {
    monthSelect.form.reset();
    setSaving(false);
});

// Stopping a full-page save leaves the current document open without a pageshow event.
window.navigation?.addEventListener("navigateerror", () => setSaving(false));

monthSelect.addEventListener("change", () => {
    pendingRead?.abort();
    monthSelect.form.submit();
});

document.addEventListener("click", (event) => {
    const link = event.target.closest("a[data-in-place]");
    if (!link || event.ctrlKey || event.metaKey || event.shiftKey) {
        return;
    }
    event.preventDefault();
    if (saving) {
        return;
    }
    pendingRead?.abort();
    pendingRead = new AbortController();
    updateInPlace(link.href, { signal: pendingRead.signal }, () => location.assign(link.href));
});

document.addEventListener("submit", async (event) => {
    const form = event.target;
    if (saving || (form.dataset.confirm && !confirm(form.dataset.confirm))) {
        event.preventDefault();
        return;
    }
    pendingRead?.abort();
    setSaving(true);
    if (!form.hasAttribute("data-in-place")) {
        return;
    }
    event.preventDefault();
    try {
        const body = new URLSearchParams(new FormData(form));
        // A lost response can follow a committed write. Never replay the POST automatically.
        form.querySelector("[role=alert]")?.remove();
        await updateInPlace(form.action, { method: "POST", body }, () => {
            const warning = document.createElement("small");
            warning.setAttribute("role", "alert");
            warning.textContent = "Could not confirm the update. Check the saved values before retrying.";
            form.append(warning);
        });
    } finally {
        setSaving(false);
    }
});
