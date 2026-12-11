import { AppService, events } from "../mygo";

export const downloadAPI = {
  validateDirectory: AppService.validateDownloadDirectory,
  fileStates: AppService.getDownloadFileStates,
  prepareDeletion: AppService.prepareDownloadDeletion,
  executeDeletion: AppService.executeDownloadDeletion,
  start: AppService.startDownload,
  cancel: AppService.cancelDownload,
  pause: AppService.pauseDownload,
  resume: AppService.resumeDownload,
  resumeWithPasscode: AppService.resumeDownloadWithPasscode,
  retry: AppService.retryDownload,
  retryTempCleanup: AppService.retryTempTransferCleanup,
  dismiss: AppService.dismissDownload,
  exportPartial: AppService.exportPartialBookArchive,
  tasks: AppService.getDownloadTasks,
  history: AppService.downloadHistory,
  duration: AppService.downloadDuration,
  thumbnail: AppService.galleryThumbnail,
  open: AppService.openDownloadRecord,
  remove: AppService.removeDownloadRecord,
  subscribe: events.progress.on,
};
