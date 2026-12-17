import { renderRouter } from "expo-router/testing-library";
import ConnectScreen from "../app/connect";

jest.mock("../src/features/session-context", () => ({
  useSession: () => ({ signIn: jest.fn(), notice: null, clearNotice: jest.fn() }),
}));

// Expo Router throws in development if a <Link asChild> child gets an array style.
test("Connect screen renders its Scan QR code link", async () => {
  const view = await renderRouter({ connect: ConnectScreen }, { initialUrl: "/connect" });
  expect(view.getByText("Scan QR code")).toBeTruthy();
});
