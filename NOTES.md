# Notes

Short notes on concepts, decisions and how the pieces connect.

## Table filtering and sorting (`src/static/table-filter.js`)

- **Where it runs:** in the browser, after the page loads. The Go server sends the
  full table already sorted alphabetically; the script only hides and reorders
  rows that are already there. No request goes back to the server.
- **Who uses it:** any `<table data-table-filter>` (Blueprints, Order Board).
  Adding `data-table-sort` too turns on clickable headings. Only the Blueprints
  table has it so far; add the attribute to `order_board.html` to sort orders.
- **Number columns** are the ones whose `<th>` has class `num`. For those, the
  script reads each cell back into a number once (`cellNumber`): it prefers the
  cell's `title` (the full value behind "5.0M"), drops commas, and treats "Inf"
  (an original blueprint's unlimited runs) as infinity.
- **Filters:** plain text means "the cell contains this". In number columns a box
  may also hold `>`, `>=`, `<`, `<=` or `=` and a number, with an optional K/M/B/T
  suffix, e.g. `>600` or `<1.5m`. Rows showing "Inf" never match one. A lone
  operator filters nothing, so the table doesn't go empty while you type.
- **Sorting:** click once for ascending, twice for descending, a third time for
  the server's order. Ties keep the server's order (JavaScript's sort is stable),
  so sorting by Owner still lists each owner's blueprints alphabetically. Cells
  with no number sort last. The heading shows the state through `aria-sort`,
  which screen readers announce and the CSS uses to draw the arrow.

- **Pinned headings:** `position: sticky` pins an element to the nearest box
  that scrolls. `.table-wrap` has `overflow`, which makes it that box, so the
  headings used to pin to a box that never scrolled (they looked unpinned).
  `.table-wrap-sticky` gives the box a height limit so it scrolls itself;
  `fit()` in the script sizes it to end at the bottom of the window.

### Decisions

- **Sort in the browser, not on the server.** The alternative was a `?sort=`
  query parameter and `ORDER BY` in SQL. Rejected because the whole table is
  already on the page and the filters are client-side too: a reload per click
  would lose what's typed in the filter boxes.
- **Headings are `<button>`s** rather than click handlers on `<th>`, so they
  can be reached with Tab and pressed with Enter or Space.
- **Infinity for "Inf"** so originals sort above every copy. Comparison filters
  (`>600` etc.) leave "Inf" rows out on purpose (Skye's choice, 2026-12-12):
  they're meant for finding copies. The `isFinite` check in `apply` does this.
- **Scroll box, not page scroll, for pinned headings** (2026-12-12). The other
  option was `overflow-x: clip` so headings pin to the page itself. Rejected for
  now because wide tables (Corporation view, small laptops) would lose columns
  off the right edge with no way to scroll to them.
