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

    home --> homeHandler["homeHandler()"]
    addCategory --> addCategoryHandler["addCategoryHandler()"]
    addExpense --> addExpenseItemHandler["addExpenseItemHandler()"]

    addCategoryHandler & addExpenseItemHandler --> parsePostForm["parsePostForm()"]
    addCategoryHandler --> newCategoryForm["newCategoryForm()"]
    addCategoryHandler --> isUniqueViolation["isUniqueViolation()"]
    addExpenseItemHandler --> newExpenseForm["newExpenseForm()"]
    newCategoryForm & newExpenseForm --> validateText["validateText()"]
    newExpenseForm --> validateTimestamp["validateTimestamp()"]
    newExpenseForm --> validateAmount["validateAmount()"]

    homeHandler --> renderHome["renderHome()"]
    addCategoryHandler & addExpenseItemHandler -- "invalid input (422)" --> renderHome
    renderHome --> loadCategoriesWithItems["loadCategoriesWithItems()"]
    renderHome --> index["templates/index.html"]
    index --> formatTime["formatTime()"]

    openDB & loadCategoriesWithItems --> categories[("table categories")]
    openDB & loadCategoriesWithItems --> expenseItems[("table expense_items")]
    addCategoryHandler & newExpenseForm --> categories
    addExpenseItemHandler --> expenseItems

    test["templates/test.html (unused)"]
```

## Input validation

The HTML attributes give quick feedback, but the server rules in `main.go` are the
ones that count. Invalid input is never saved: the page is returned with status 422,
a message beside each bad field, and the submitted values still filled in.
