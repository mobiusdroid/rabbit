# Architecture

A single Go binary serves one HTML page and stores its data in SQLite (`notes.db`).

`architecture_test.go` compares the diagram with the code. Every function, route,
table and template must appear in both, so update the diagram when any of them change.

```mermaid
flowchart TD
    main["main()"] --> openDB["openDB()"]
    main --> home["GET /"]
    main --> addCategory["POST /add-category"]
    main --> addExpense["POST /add-expense-item"]
    main --> showEdit["GET /edit-expense-item"]
    main --> saveEdit["POST /edit-expense-item"]
    main --> deleteExpense["POST /delete-expense-item"]
    main --> setBudget["POST /set-budget"]

    home --> homeHandler["homeHandler()"]
    addCategory --> addCategoryHandler["addCategoryHandler()"]
    addExpense --> addExpenseItemHandler["addExpenseItemHandler()"]
    showEdit & saveEdit --> editExpenseItemHandler["editExpenseItemHandler()"]
    deleteExpense --> deleteExpenseItemHandler["deleteExpenseItemHandler()"]
    setBudget --> setBudgetHandler["setBudgetHandler()"]

    addCategoryHandler & addExpenseItemHandler & editExpenseItemHandler & deleteExpenseItemHandler & setBudgetHandler --> parsePostForm["parsePostForm()"]
    addCategoryHandler --> newCategoryForm["newCategoryForm()"]
    addCategoryHandler --> isUniqueViolation["isUniqueViolation()"]
    addExpenseItemHandler & editExpenseItemHandler --> newExpenseForm["newExpenseForm()"]
    editExpenseItemHandler --> loadExpenseForm["loadExpenseForm()"]
    newCategoryForm & newExpenseForm --> validateText["validateText()"]
    newExpenseForm --> validateTimestamp["validateTimestamp()"]
    newExpenseForm & setBudgetHandler --> validateAmount["validateAmount()"]

    homeHandler --> renderHome["renderHome()"]
    editExpenseItemHandler -- "row as form" --> renderHome
    addCategoryHandler & addExpenseItemHandler & editExpenseItemHandler & setBudgetHandler -- "invalid input (422)" --> renderHome
    renderHome --> loadCategoriesWithItems["loadCategoriesWithItems()"]
    renderHome --> loadBudget["loadBudget()"]
    renderHome & setBudgetHandler --> currentMonth["currentMonth()"]
    renderHome --> index["templates/index.html"]
    index --> formatTime["formatTime()"]

    openDB & loadCategoriesWithItems --> categories[("table categories")]
    openDB & loadCategoriesWithItems --> expenseItems[("table expense_items")]
    addCategoryHandler & newExpenseForm --> categories
    addExpenseItemHandler & editExpenseItemHandler & loadExpenseForm & deleteExpenseItemHandler --> expenseItems
    openDB & loadBudget & setBudgetHandler --> monthlyBudget[("table monthly_budget")]

    test["templates/test.html (unused)"]
```

## Monthly budget

`monthly_budget` holds one overall budget per month, keyed by `month` as `YYYY-MM` text in
the server's local time. The server always uses the current month, so saving again
replaces that month's amount and a new month starts without a budget.

## Editing in place

`GET /edit-expense-item` returns the home page with that item's table row rendered as a
form. A small script in `templates/index.html` fetches it and swaps in only the expense
list and month total, so the page does not reload. Without the script, the same links
and form work through normal page loads.

## Input validation

The HTML attributes give quick feedback, but the server rules in `main.go` are the
ones that count. Invalid input is never saved: the page is returned with status 422,
a message beside each bad field, and the submitted values still filled in.
