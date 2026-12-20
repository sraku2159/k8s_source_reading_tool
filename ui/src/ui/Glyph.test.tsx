import { cleanup, render } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { DisclosureGlyph } from "./Glyph";

afterEach(cleanup);

describe("DisclosureGlyph", () => {
  it("marks whether it is open so the CSS turns it down, and is not read aloud", () => {
    const closed = render(<DisclosureGlyph open={false} />).container.querySelector("svg");
    expect(closed?.getAttribute("data-open")).toBe("false");
    expect(closed?.getAttribute("aria-hidden")).toBe("true");
    expect(closed?.classList.contains("kd-disclosure")).toBe(true);
    cleanup();
    const open = render(<DisclosureGlyph open />).container.querySelector("svg");
    expect(open?.getAttribute("data-open")).toBe("true");
  });
});
