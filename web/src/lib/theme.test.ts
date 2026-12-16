import { getTheme, setTheme, applyTheme } from "./theme";

function mockMatchMedia(dark: boolean) {
  window.matchMedia = ((query: string) => ({
    matches: dark && query.includes("dark"),
    media: query,
    addEventListener() {},
    removeEventListener() {},
    addListener() {},
    removeListener() {},
    dispatchEvent: () => false,
    onchange: null,
  })) as unknown as typeof window.matchMedia;
}

describe("theme", () => {
  it("follows the system when nothing is stored", () => {
    mockMatchMedia(true);
    expect(getTheme()).toBe("studio");
    mockMatchMedia(false);
    expect(getTheme()).toBe("paper");
  });
  it("a stored choice wins", () => {
    mockMatchMedia(true);
    localStorage.setItem("fb-theme", "paper");
    expect(getTheme()).toBe("paper");
  });
  it("ignores junk in storage", () => {
    localStorage.setItem("fb-theme", "neon");
    mockMatchMedia(false);
    expect(getTheme()).toBe("paper");
  });
  it("setTheme stores and applies", () => {
    setTheme("studio");
    expect(localStorage.getItem("fb-theme")).toBe("studio");
    expect(document.documentElement.dataset.theme).toBe("studio");
  });
  it("applyTheme only sets the attribute", () => {
    applyTheme("paper");
    expect(document.documentElement.dataset.theme).toBe("paper");
    expect(localStorage.getItem("fb-theme")).toBeNull();
  });
});
