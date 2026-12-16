import { createContext, useContext } from 'react';
import { filesApi } from '@/shared/api/client';

/** A stored file, by whatever the links it is opened with know it by. */
export interface LinkedFile {
  /** The file's key in storage or, for a file another service hands out (a meeting's), its id there. */
  objectKey: string;
  filename: string;
}

/**
 * How a stored file is opened: a short-lived address to show it in place
 * (inline) or to save it. Files in channels and tasks are asked of the files
 * service by key; a meeting's files are asked of the meeting, which decides who
 * may open them, guests included.
 */
export type FileLinks = (file: LinkedFile, inline: boolean) => Promise<string>;

export const storedFileLinks: FileLinks = async (file, inline) => {
  const { data } = await filesApi.getDownloadUrl(file.objectKey, file.filename, inline);
  return data.downloadUrl;
};

export const FileLinksContext = createContext<FileLinks>(storedFileLinks);

/** How the files on this part of the page are opened. */
export function useFileLinks(): FileLinks {
  return useContext(FileLinksContext);
}
