import { afterEach, describe, expect, it } from "vitest";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { DataTable } from "./DataTable";

afterEach(cleanup);

const rows = [
  { name: "core-sw02", n: 2 },
  { name: "core-sw10", n: 10 },
  { name: "edge-rt01", n: 1 },
];

function names() {
  return screen.getAllByRole("row").slice(1).map((r) => r.querySelector("td")!.textContent);
}

describe("DataTable", () => {
  it("sorts naturally, re-sorts on header click and filters", () => {
    localStorage.clear();
    render(
      <DataTable
        id="t"
        noun="device"
        rows={rows}
        rowKey={(r) => r.name}
        columns={[
          { key: "name", label: "Name", value: (r) => r.name },
          { key: "n", label: "N", numeric: true, value: (r) => r.n },
        ]}
      />,
    );
    expect(names()).toEqual(["core-sw02", "core-sw10", "edge-rt01"]);
    fireEvent.click(screen.getByRole("columnheader", { name: /^N\b/ }));
    fireEvent.click(screen.getByRole("columnheader", { name: /^N\b/ }));
    expect(names()).toEqual(["core-sw10", "core-sw02", "edge-rt01"]);
    fireEvent.change(screen.getByRole("searchbox"), { target: { value: "core" } });
    expect(names()).toHaveLength(2);
    expect(screen.getByText(/2 of 3/)).toBeTruthy();
  });
});
