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
        return fallback();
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

// Going back can restore the page as it was left, with the next month already chosen.
window.addEventListener("pageshow", () => document.getElementById("month-form").reset());

document.querySelector("#month-form select").addEventListener("change", (event) => event.target.form.submit());

document.addEventListener("click", (event) => {
    const link = event.target.closest("a[data-in-place]");
    if (!link || event.ctrlKey || event.metaKey || event.shiftKey) {
        return;
    }
    event.preventDefault();
    updateInPlace(link.href, {}, () => location.assign(link.href));
});

document.addEventListener("submit", (event) => {
    const form = event.target;
    if (form.dataset.confirm && !confirm(form.dataset.confirm)) {
        event.preventDefault();
        return;
    }
    // Not form.id: the hidden field named "id" shadows that property.
    if (!form.matches("#edit-form, #edit-category-form")) {
        return;
    }
    event.preventDefault();
    const body = new URLSearchParams(new FormData(form));
    // A lost response can follow a committed write. Never replay the POST automatically.
    form.querySelector("[role=alert]")?.remove();
    updateInPlace(form.action, { method: "POST", body }, () => {
        const warning = document.createElement("small");
        warning.setAttribute("role", "alert");
        warning.textContent = "Could not confirm the update. Check the saved values before retrying.";
        form.append(warning);
    });
});
