import { act, fireEvent, render } from "@testing-library/react-native";
import type { File } from "../src/api/types";
import { Preview } from "../src/features/preview";

const mockPreview = jest.fn();
const mockDownload = jest.fn();
const mockPush = jest.fn();
const mockClient = { preview: mockPreview };
const mockGuard = jest.fn();
jest.mock("../src/features/session-context", () => ({ useSession: () => ({ client: mockClient, guard: mockGuard }) }));
jest.mock("../src/features/queue-context", () => ({ useQueue: () => ({ download: mockDownload }) }));
jest.mock("../src/features/phone-files", () => ({ phone: {} }));
jest.mock("expo-router", () => ({ useRouter: () => ({ push: mockPush }) }));
jest.mock("@expo/vector-icons/Feather", () => () => null);
jest.mock("react-native-safe-area-context", () => ({ useSafeAreaInsets: () => ({ top: 0, bottom: 0 }) }));

const file = { id: "photo", name: "sunset.jpg", size: 123, type: "image/jpeg", updatedAt: "2026-01-01" } as File;

beforeEach(() => jest.clearAllMocks());

test("previewing an image queues nothing until the explicit Download action", async () => {
  mockPreview.mockResolvedValue({ url: "https://storage.example.test/image" });
  const close = jest.fn();
  const screen = await render(<Preview file={file} close={close} />);
  expect(mockPreview).toHaveBeenCalledWith(file.id);
  expect(mockDownload).not.toHaveBeenCalled();
  await fireEvent.press(screen.getByText("Download"));
  expect(mockDownload).toHaveBeenCalledTimes(1);
  expect(mockDownload).toHaveBeenCalledWith(file);
  expect(close).toHaveBeenCalled();
  expect(mockPush).toHaveBeenCalledWith("/transfers");
});

test("closing an unsupported preview fetches no storage link and creates no transfer", async () => {
  const close = jest.fn();
  const screen = await render(<Preview file={{ ...file, name: "project.zip", type: "application/zip" }} close={close} />);
  expect(screen.getByText("No preview available")).toBeTruthy();
  await fireEvent.press(screen.getByLabelText("Close preview"));
  expect(close).toHaveBeenCalled();
  expect(mockPreview).not.toHaveBeenCalled();
  expect(mockDownload).not.toHaveBeenCalled();
});

describe("image preview loading", () => {
  const image = async () => {
    mockPreview.mockResolvedValue({ url: "https://storage.example.test/image" });
    const screen = await render(<Preview file={file} close={jest.fn()} />);
    return { screen, img: screen.getByTestId("preview-image") };
  };

  test("shows a spinner until the image has loaded", async () => {
    const { screen, img } = await image();
    expect(screen.getByLabelText("Loading preview")).toBeTruthy();
    await fireEvent(img, "load");
    expect(screen.queryByLabelText("Loading preview")).toBeNull();
  });

  test("says the image can't be shown when it fails to load", async () => {
    const { screen, img } = await image();
    await fireEvent(img, "error");
    expect(screen.getByText("Preview unavailable")).toBeTruthy();
    expect(screen.queryByLabelText("Loading preview")).toBeNull();
  });

  test("keeps a loaded image after the timeout would have fired", async () => {
    jest.useFakeTimers();
    try {
      const { screen, img } = await image();
      await fireEvent(img, "load");
      await act(() => { jest.advanceTimersByTime(30_000); });
      expect(screen.queryByText("Preview unavailable")).toBeNull();
    } finally {
      jest.useRealTimers();
    }
  });

  test("gives up when storage never answers", async () => {
    jest.useFakeTimers();
    try {
      const { screen } = await image();
      await act(() => { jest.advanceTimersByTime(30_000); });
      expect(screen.getByText("Preview unavailable")).toBeTruthy();
      expect(screen.getByText(/took too long/)).toBeTruthy();
    } finally {
      jest.useRealTimers();
    }
  });
});
