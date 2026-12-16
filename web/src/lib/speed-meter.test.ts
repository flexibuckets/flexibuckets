import { SpeedMeter } from "./speed-meter";

it("averages speed over the window and derives an ETA", () => {
  const m = new SpeedMeter();
  m.reset(0, 0);
  expect(m.speed()).toBe(0);
  m.add(1000, 1000);
  expect(m.speed()).toBe(1000);
  expect(m.eta(5000)).toBe(5);
  m.add(2000, 2000);
  expect(m.speed()).toBe(1000);
});

it("drops samples older than the window", () => {
  const m = new SpeedMeter();
  m.reset(0, 0);
  m.add(5000, 1000); // burst
  m.add(5000, 9000); // idle since
  expect(m.speed()).toBe(0); // the burst is outside the window
});

it("has no ETA without speed", () => {
  const m = new SpeedMeter();
  m.reset(0, 0);
  expect(m.eta(10)).toBeNull();
});
