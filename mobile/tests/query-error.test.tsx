import { render } from "@testing-library/react-native";
import { ApiError } from "../src/api/client";
import { OUTDATED_COPY, QueryError, UNREACHABLE_COPY, isOutdatedServer } from "../src/features/query-error";

test("a missing route means the server is too old for phone browsing", () => {
  expect(isOutdatedServer(new ApiError(404, "Not found"))).toBe(true);
  expect(isOutdatedServer(new ApiError(404, "File or folder not found"))).toBe(false);
  expect(isOutdatedServer(new ApiError(500, "Not found"))).toBe(false);
  expect(isOutdatedServer(new Error("Not found"))).toBe(false);
});

test("QueryError explains that the server needs updating", async () => {
  const view = await render(<QueryError error={new ApiError(404, "Not found")} onRetry={() => {}} />);
  expect(view.getByText(OUTDATED_COPY)).toBeTruthy();
});

test("QueryError keeps the server's message for other errors", async () => {
  const view = await render(
    <QueryError error={new ApiError(404, "File or folder not found")} onRetry={() => {}} />,
  );
  expect(view.getByText("File or folder not found")).toBeTruthy();
});

test("QueryError says the server can't be reached instead of showing the raw network error", async () => {
  const raw = "fetch failed: java.net.ConnectException: Failed to connect to /192.168.10.33:8080";
  const view = await render(<QueryError error={new TypeError(raw)} onRetry={() => {}} />);
  expect(view.getByText(UNREACHABLE_COPY)).toBeTruthy();
  expect(view.queryByText(raw)).toBeNull();
});
