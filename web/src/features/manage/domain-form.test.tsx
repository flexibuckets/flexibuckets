import { fireEvent, render, screen, waitFor } from "@testing-library/react";

import { DomainForm, freeDomain, parseFreeDomain } from "./domain-form";

describe("free domains", () => {
  it("builds and recognizes dashed IP names", () => {
    expect(freeDomain("3.81.68.127", "sslip.io")).toBe("3-81-68-127.sslip.io");
    expect(parseFreeDomain("3-81-68-127.traefik.me")).toEqual({ service: "traefik.me", ip: "3.81.68.127" });
    expect(parseFreeDomain("files.example.com")).toBeNull();
    expect(parseFreeDomain("files.nip.io")).toBeNull();
  });
});

describe("DomainForm", () => {
  it("defaults to a free domain from the server's IP when none is set", async () => {
    const save = vi.fn(async () => true);
    render(<DomainForm domain="" https={false} serverIp="3.81.68.127" save={save} />);
    expect(screen.getByLabelText("Address")).toHaveValue("sslip.io");
    expect(screen.getByText(/https:\/\/3-81-68-127\.sslip\.io/)).toBeInTheDocument();

    fireEvent.change(screen.getByLabelText("Address"), { target: { value: "nip.io" } });
    fireEvent.click(screen.getByRole("button", { name: "Save domain" }));
    await waitFor(() => expect(save).toHaveBeenCalledWith("3-81-68-127.nip.io", true));
  });

  it("saves an own domain and reopens on a saved free one", async () => {
    const save = vi.fn(async () => true);
    const { unmount } = render(<DomainForm domain="" https serverIp="" save={save} />);
    expect(screen.getByLabelText("Address")).toHaveValue("own");
    fireEvent.change(screen.getByLabelText("Domain"), { target: { value: "files.example.com" } });
    fireEvent.change(screen.getByLabelText("Protocol"), { target: { value: "HTTP" } });
    fireEvent.click(screen.getByRole("button", { name: "Save domain" }));
    await waitFor(() => expect(save).toHaveBeenCalledWith("files.example.com", false));
    unmount();

    render(<DomainForm domain="10-0-0-5.traefik.me" https serverIp="3.81.68.127" save={save} />);
    expect(screen.getByLabelText("Address")).toHaveValue("traefik.me");
    expect(screen.getByLabelText("Server's public IP address")).toHaveValue("10.0.0.5");
  });

  it("won't save a free domain without a valid IP", () => {
    render(<DomainForm domain="" https serverIp="" save={vi.fn()} />);
    fireEvent.change(screen.getByLabelText("Address"), { target: { value: "sslip.io" } });
    fireEvent.change(screen.getByLabelText("Server's public IP address"), { target: { value: "300.1.1.1" } });
    expect(screen.getByRole("button", { name: "Save domain" })).toBeDisabled();
  });
});
