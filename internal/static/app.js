/**
 * Fetches url with the supplied options and updates only the affected sections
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
        if (!options.signal?.aborted) {
            fallback();
        }
        return;
    }
    // The response body may already have finished downloading when the user changes rows.
    if (options.signal?.aborted) {
        return;
    }
    const sections = ["expenses", "month-total", "history", "category-history"];
    if (!page?.getElementById("expense-category") || sections.some(id => !page.getElementById(id))) {
        return fallback();
    }
    for (const id of sections) {
        document.getElementById(id).replaceWith(page.getElementById(id));
    }
    // Only the options, so a renamed category shows up without losing the choice made here.
    const select = document.getElementById("expense-category");
    const chosen = select.value;
    select.replaceChildren(...page.getElementById("expense-category").options);
    select.value = chosen;
    const row = document.querySelector(new URL(url, location.href).hash);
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
    document.querySelector("#month-form select").disabled = busy;
}

// History can restore a page with a pending navigation's selection and disabled buttons.
window.addEventListener("pageshow", () => {
    document.getElementById("month-form").reset();
    setSaving(false);
});

// Stopping a full-page save leaves the current document open without a pageshow event.
window.navigation?.addEventListener("navigateerror", () => setSaving(false));

document.querySelector("#month-form select").addEventListener("change", (event) => {
    pendingRead?.abort();
    event.target.form.submit();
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
    // Not form.id: the hidden field named "id" shadows that property.
    if (!form.matches("#edit-form, #edit-category-form")) {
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
