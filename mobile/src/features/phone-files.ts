import { requireNativeModule, NativeModule } from "expo";
import type { Source } from "../domain/transfers";

declare class PhoneFiles extends NativeModule<{ progress: (event: { id: string; bytes: number }) => void }> {
  children(uri: string): Promise<Source[]>;
  stat(uri: string): Promise<Source>;
  put(id: string, uri: string, url: string, start: number, length: number): Promise<number>;
  cancel(id: string): void;
  saveDownload(uri: string, name: string, mime: string): Promise<string>;
  pdfPage(uri: string, index: number): Promise<{ uri: string; pages: number }>;
}

export const phone = requireNativeModule<PhoneFiles>("PhoneFiles");
