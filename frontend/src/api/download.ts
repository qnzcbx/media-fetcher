import { DesktopService, events } from "../mygo";

export const downloadAPI = {
  validateDirectory: DesktopService.validateDownloadDirectory,
  fileStates: DesktopService.getDownloadFileStates,
  prepareDeletion: DesktopService.prepareDownloadDeletion,
  executeDeletion: DesktopService.executeDownloadDeletion,
  start: DesktopService.startDownload,
  cancel: DesktopService.cancelDownload,
  pause: DesktopService.pauseDownload,
  resume: DesktopService.resumeDownload,
  resumeWithPasscode: DesktopService.resumeDownloadWithPasscode,
  retry: DesktopService.retryDownload,
  retryTempCleanup: DesktopService.retryTempTransferCleanup,
  dismiss: DesktopService.dismissDownload,
  exportPartial: DesktopService.exportPartialBookArchive,
  tasks: DesktopService.getDownloadTasks,
  history: DesktopService.downloadHistory,
  duration: DesktopService.downloadDuration,
  thumbnail: DesktopService.galleryThumbnail,
  open: DesktopService.openDownloadRecord,
  remove: DesktopService.removeDownloadRecord,
  subscribe: events.progress.on,
};
