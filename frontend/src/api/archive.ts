import { DesktopService, events } from "../mygo";

export const archiveAPI = {
  selectLocalArchive: DesktopService.selectLocalArchive,
  selectExtractDir: DesktopService.selectArchiveExtractDir,
  inspect: DesktopService.inspectArchive,
  inspectDownload: DesktopService.inspectDownloadArchive,
  listDirectory: DesktopService.listArchiveDirectory,
  startExtract: DesktopService.startArchiveExtract,
  cancelExtract: DesktopService.cancelArchiveExtract,
  openOutputDir: DesktopService.openArchiveOutputDir,
  subscribe: events.archiveProgress.on,
};
