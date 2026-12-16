import { render, screen } from "@testing-library/react";
import { Avatar } from "./avatar";
import { Field } from "./field";
import { Input } from "./input";

describe("ui kit", () => {
  it("Field shows the error as an alert and links the label", () => {
    render(
      <Field label="Email" error="Wrong email">
        <Input />
      </Field>,
    );
    expect(screen.getByRole("alert")).toHaveTextContent("Wrong email");
    expect(screen.getByRole("alert")).toHaveClass("text-danger");
    expect(screen.getByLabelText("Email")).toHaveAttribute("aria-invalid", "true");
  });
  it("Field has no alert without an error", () => {
    render(
      <Field label="Email">
        <Input />
      </Field>,
    );
    expect(screen.queryByRole("alert")).toBeNull();
  });
  it("Avatar shows initials", () => {
    render(<Avatar name="Shivam Chaudhary" />);
    expect(screen.getByText("SC")).toBeInTheDocument();
  });
  it("Field keeps an existing aria-describedby", () => {
    render(
      <Field label="Email" error="Wrong email">
        <Input aria-describedby="hint" />
      </Field>,
    );
    const ids = screen.getByLabelText("Email").getAttribute("aria-describedby")!.split(" ");
    expect(ids).toContain("hint");
    expect(ids).toHaveLength(2);
  });
});
