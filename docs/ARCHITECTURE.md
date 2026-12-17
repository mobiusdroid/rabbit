# Architecture

A single Go binary serves one HTML page and stores its data in SQLite (`notes.db`).

`architecture_test.go` compares the diagram with the code. Every function, route,
table and template must appear in both, so update the diagram when any of them change.

```mermaid
flowchart TD
    main["main()"] --> openDB["openDB()"]
    openDB --> addBalanceColumns["addBalanceColumns()"]
    openDB --> ensureDefaultCategory["ensureDefaultCategory()"]
    main --> home["GET /"]
    main --> addCategory["POST /add-category"]
    main --> showEditCategory["GET /edit-category"]
    main --> saveEditCategory["POST /edit-category"]
    main --> deleteCategoryRoute["POST /delete-category"]
    main --> addExpense["POST /add-expense-item"]
    main --> showEdit["GET /edit-expense-item"]
    main --> saveEdit["POST /edit-expense-item"]
    main --> deleteExpense["POST /delete-expense-item"]
    main --> setBudget["POST /set-budget"]

    home --> homeHandler["homeHandler()"]
    addCategory --> addCategoryHandler["addCategoryHandler()"]
    showEditCategory & saveEditCategory --> editCategoryHandler["editCategoryHandler()"]
    deleteCategoryRoute --> deleteCategoryHandler["deleteCategoryHandler()"]
    addExpense --> addExpenseItemHandler["addExpenseItemHandler()"]
    showEdit & saveEdit --> editExpenseItemHandler["editExpenseItemHandler()"]
    deleteExpense --> deleteExpenseItemHandler["deleteExpenseItemHandler()"]
    setBudget --> setBudgetHandler["setBudgetHandler()"]

    addCategoryHandler & editCategoryHandler & deleteCategoryHandler & addExpenseItemHandler & editExpenseItemHandler & deleteExpenseItemHandler & setBudgetHandler --> parsePostForm["parsePostForm()"]
    editCategoryHandler --> loadCategoryForm["loadCategoryForm()"]
    deleteCategoryHandler --> deleteCategory["deleteCategory()"]
    addCategoryHandler & editCategoryHandler --> newCategoryForm["newCategoryForm()"]
    addCategoryHandler & editCategoryHandler --> isUniqueViolation["isUniqueViolation()"]
    addExpenseItemHandler & editExpenseItemHandler --> newExpenseForm["newExpenseForm()"]
    editExpenseItemHandler --> loadExpenseForm["loadExpenseForm()"]
    newCategoryForm & newExpenseForm --> validateText["validateText()"]
    newExpenseForm --> validateTimestamp["validateTimestamp()"]
    newExpenseForm & setBudgetHandler --> validateAmount["validateAmount()"]

    homeHandler --> renderHome["renderHome()"]
    editExpenseItemHandler -- "row as form" --> renderHome
    editCategoryHandler -- "heading as form" --> renderHome
    addCategoryHandler & editCategoryHandler & addExpenseItemHandler & editExpenseItemHandler & setBudgetHandler -- "invalid input (422)" --> renderHome
    renderHome --> loadCategoriesWithItems["loadCategoriesWithItems()"]
    renderHome --> loadBudget["loadBudget()"]
    renderHome & setBudgetHandler --> currentMonth["currentMonth()"]
    renderHome --> currentMonthWord["currentMonthWord()"]
    renderHome --> loadHistory["loadHistory()"]
    renderHome --> newHistoryChart["newHistoryChart()"]
    newHistoryChart --> tickStep["tickStep()"]
    newHistoryChart --> axisLabel["axisLabel()"]
    newHistoryChart --> barPath["barPath()"]
    renderHome --> index["templates/index.html"]
    index --> formatTime["formatTime()"]

    openDB & loadCategoriesWithItems --> categories[("table categories")]
    openDB & loadCategoriesWithItems --> expenseItems[("table expense_items")]
    addCategoryHandler & editCategoryHandler & loadCategoryForm & deleteCategory & ensureDefaultCategory & newExpenseForm --> categories
    deleteCategory -- "moves to default category" --> expenseItems
    addExpenseItemHandler & editExpenseItemHandler & deleteExpenseItemHandler & setBudgetHandler --> execAndUpdateBalances["execAndUpdateBalances()"]
    loadExpenseForm & execAndUpdateBalances & addBalanceColumns --> expenseItems
    openDB & loadBudget & loadHistory & execAndUpdateBalances & addBalanceColumns --> monthlyBudget[("table monthly_budget")]

    test["templates/test.html (unused)"]
```

## Default category

`openDB()` makes sure there is always one category whose `slug` is `uncategorized`. It
can be renamed, because the slug identifies it, but not deleted. Deleting any other
category first moves its expenses from every month to the default one, in the same
transaction, so no expense is lost and the monthly totals and balances do not change.

## Monthly budget

`monthly_budget` holds one overall budget per month, keyed by `month` as `YYYY-MM` text in
the server's local time. The server always uses the current month, so saving again
replaces that month's amount. A new month has no row until a budget is saved or an expense
is dated in it. If the expense comes first, the row gets an `amount` of 0, so all of that
month's spending counts as a deficit until a budget is set.

Each row also saves the month's `surplus` (budget left) and `deficit` (amount overspent).
At most one is above zero, and both are zero when the budget is spent exactly. They are
updated in the same transaction as every budget change and every added, edited or deleted
expense. An expense counts towards the month it is dated, not the month it was entered, so
a late entry corrects a past month. `openDB()` adds the columns to older databases and
fills them in.

## Spending chart

The chart at the bottom of the page covers the last 12 months, including the current one.
It reads only `monthly_budget`, since a month's total is `amount - surplus + deficit`.
Go works out the positions and the template draws them as inline SVG, so the chart needs
no JavaScript or extra library. Money left under the budget is drawn in pale green and
spending over it in red. A month with an `amount` of 0 is drawn in gray as having
no budget, with a dash for its deficit in the table below the chart, and a month without a
row is left empty.

## Editing in place

`GET /edit-category` works the same way as the expense editing described here, with the
category's heading as the form.

`GET /edit-expense-item` returns the home page with that item's table row rendered as a
form. A small script in `templates/index.html` fetches it and swaps in only the expense
list, month total and chart, so the page does not reload. Without the script, the same links
and form work through normal page loads.

## Input validation

The HTML attributes give quick feedback, but the server rules in `main.go` are the
ones that count. Invalid input is never saved: the page is returned with status 422,
a message beside each bad field, and the submitted values still filled in.
