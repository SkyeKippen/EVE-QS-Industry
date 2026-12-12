// Adds a row of filter boxes under the header of any table marked
// data-table-filter, one per column that has a heading, so each box sits in
// its column and matches its width. As the user types, rows whose cells do
// not contain every box's text (ignoring case and thousands commas) are hidden.
// In number columns (th.num) a box can also hold a comparison such as ">600",
// ">=5", "<1.5m" or "=4", which is checked against the cell's value.
//
// A table also marked data-table-sort gets clickable headings: one click sorts
// by that column ascending, a second descending, a third back to the order the
// server sent.
(function () {
    document.querySelectorAll("table[data-table-filter]").forEach(function (table) {
        const headRow = table.tHead && table.tHead.rows[0];
        const body = table.tBodies[0];
        if (!headRow || !body) return;

        const rows = Array.from(body.rows).filter(function (row) {
            return !row.querySelector("td.empty");
        });
        if (rows.length === 0) return;

        function normalize(text) {
            return text.replace(/,/g, "").replace(/\s+/g, " ").trim().toLowerCase();
        }

        // The number a cell stands for. The title holds the full value behind
        // an abbreviated one (5.0M), so it is read first. "Inf" (an original
        // blueprint's unlimited runs) counts as infinity, so it sorts above
        // every copy; comparison filters leave it out. Cells with no number
        // give NaN.
        function cellNumber(cell) {
            const text = (cell.title || cell.textContent).replace(/,/g, "");
            if (/\binf\b/i.test(text)) return Infinity;
            const m = text.match(/-?\d+(\.\d+)?/);
            return m ? parseFloat(m[0]) : NaN;
        }

        const numericCol = Array.from(headRow.cells).map(function (th) {
            return th.classList.contains("num");
        });
        const cellNum = rows.map(function (row) {
            return Array.from(row.cells).map(function (cell, col) {
                return numericCol[col] ? cellNumber(cell) : NaN;
            });
        });

        // Cell text is read once; the table does not change after load. A
        // cell's title (the full value behind an abbreviated one like 5.0M)
        // is matched too, so typing 5000000 still finds it.
        const cellText = rows.map(function (row) {
            return Array.from(row.cells).map(function (cell) {
                return normalize(cell.textContent + (cell.title ? " " + cell.title : ""));
            });
        });

        const filterRow = document.createElement("tr");
        filterRow.className = "filter-row";
        const inputs = [];
        Array.from(headRow.cells).forEach(function (th, col) {
            const cell = document.createElement("th");
            const label = th.textContent.trim();
            if (label) {
                const input = document.createElement("input");
                input.type = "search";
                input.placeholder = "Filter";
                input.setAttribute("aria-label", "Filter " + label);
                input.dataset.col = col;
                // ME/TE columns match the whole number, so "4" or "4%" finds
                // 4% but not 14%.
                if (th.classList.contains("col-efficiency")) input.dataset.exact = "";
                input.addEventListener("input", apply);
                cell.appendChild(input);
                inputs.push(input);
            }
            filterRow.appendChild(cell);
        });
        table.tHead.appendChild(filterRow);

        // Both header rows stay pinned while scrolling: the filter row sits
        // just under the heading row.
        function pin() {
            const top = headRow.offsetHeight + "px";
            Array.from(filterRow.cells).forEach(function (cell) { cell.style.top = top; });
        }
        pin();
        window.addEventListener("resize", pin);

        // A .table-wrap-sticky box scrolls inside itself (see style.css).
        // Make it end at the bottom of the window, so the whole table, its
        // sideways scrollbar included, is on screen without scrolling the
        // page. Never shorter than 320px, so short windows still see rows.
        const wrap = table.closest(".table-wrap-sticky");
        function fit() {
            const top = wrap.getBoundingClientRect().top + window.scrollY;
            wrap.style.maxHeight = Math.max(320, window.innerHeight - top - 16) + "px";
        }
        if (wrap) {
            fit();
            window.addEventListener("resize", fit);
        }

        const noMatch = document.createElement("tr");
        noMatch.innerHTML = '<td class="empty">No rows match the filters.</td>';
        noMatch.firstChild.colSpan = headRow.cells.length;
        noMatch.hidden = true;
        body.appendChild(noMatch);

        // ">600", ">= 1.5k", "<10%" and so on: an operator, then a number with
        // an optional K/M/B/T suffix like the ones the order board shows.
        const comparison = /^(>=|<=|>|<|=)\s*(-?\d*\.?\d+)\s*([kmbt]?)\s*%?\s*(isk)?$/;
        const scale = { "": 1, k: 1e3, m: 1e6, b: 1e9, t: 1e12 };
        const compare = {
            ">": function (a, b) { return a > b; },
            ">=": function (a, b) { return a >= b; },
            "<": function (a, b) { return a < b; },
            "<=": function (a, b) { return a <= b; },
            "=": function (a, b) { return a === b; },
        };

        function apply() {
            const terms = inputs
                .map(function (input) {
                    const col = +input.dataset.col;
                    const exact = "exact" in input.dataset;
                    let text = normalize(input.value);
                    if (numericCol[col]) {
                        const m = text.match(comparison);
                        if (m) return { col: col, op: m[1], value: parseFloat(m[2]) * scale[m[3]] };
                        // A lone operator while the user is still typing
                        // filters nothing, rather than hiding every row.
                        if (/^[<>=]+$/.test(text)) return null;
                    }
                    if (exact) text = text.replace(/%/g, "").trim();
                    return { col: col, text: text, exact: exact };
                })
                .filter(function (term) { return term && (term.op || term.text !== ""); });
            let shown = 0;
            rows.forEach(function (row, i) {
                const match = terms.every(function (term) {
                    // "Inf" (an original's unlimited runs) never passes a
                    // comparison, so ">600" lists only copies.
                    if (term.op) {
                        const n = cellNum[i][term.col];
                        return isFinite(n) && compare[term.op](n, term.value);
                    }
                    const cell = cellText[i][term.col] || "";
                    if (term.exact) return cell.replace(/%/g, "").trim() === term.text;
                    return cell.includes(term.text);
                });
                row.hidden = !match;
                if (match) shown++;
            });
            noMatch.hidden = shown > 0;
        }

        if ("tableSort" in table.dataset) addSorting();

        function addSorting() {
            // Which column is sorted and which way: 1 ascending, -1
            // descending, 0 the server's order.
            let sortCol = -1;
            let sortDir = 0;
            const buttons = [];

            Array.from(headRow.cells).forEach(function (th, col) {
                const label = th.textContent.trim();
                if (!label) return;
                // A button (not a click handler on the th) so the heading
                // can be reached and pressed from the keyboard.
                const button = document.createElement("button");
                button.type = "button";
                button.className = "sort-button";
                button.textContent = label;
                th.textContent = "";
                th.appendChild(button);
                button.addEventListener("click", function () {
                    if (sortCol !== col) { sortCol = col; sortDir = 1; }
                    else if (sortDir === 1) sortDir = -1;
                    else { sortCol = -1; sortDir = 0; }
                    sort();
                });
                buttons.push({ th: th, col: col });
            });

            function sort() {
                const order = rows.map(function (row, i) { return i; });
                if (sortDir !== 0) {
                    order.sort(function (a, b) {
                        let diff;
                        if (numericCol[sortCol]) {
                            const x = cellNum[a][sortCol], y = cellNum[b][sortCol];
                            // Cells without a number go last either way.
                            if (isNaN(x) || isNaN(y)) return isNaN(x) - isNaN(y) || a - b;
                            diff = x === y ? 0 : (x < y ? -1 : 1);
                        } else {
                            diff = (cellText[a][sortCol] || "").localeCompare(cellText[b][sortCol] || "");
                        }
                        // Ties keep the server's order, so sorting by Owner
                        // still lists each owner's blueprints alphabetically.
                        return diff * sortDir || a - b;
                    });
                }
                order.forEach(function (i) { body.appendChild(rows[i]); });
                body.appendChild(noMatch);

                buttons.forEach(function (b) {
                    if (b.col === sortCol && sortDir !== 0) {
                        b.th.setAttribute("aria-sort", sortDir === 1 ? "ascending" : "descending");
                    } else {
                        b.th.removeAttribute("aria-sort");
                    }
                });
            }
        }
    });
})();
