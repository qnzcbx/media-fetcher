import { AppService, events } from "../mygo";

export const archiveAPI = {
  selectLocalArchive: AppService.selectLocalArchive,
  selectExtractDir: AppService.selectArchiveExtractDir,
  inspect: AppService.inspectArchive,
  inspectDownload: AppService.inspectDownloadArchive,
  listDirectory: AppService.listArchiveDirectory,
  startExtract: AppService.startArchiveExtract,
  cancelExtract: AppService.cancelArchiveExtract,
  openOutputDir: AppService.openArchiveOutputDir,
  subscribe: events.archiveProgress.on,
};
