import { DesktopService } from "../mygo";

export const extractMedia = async (url: string, accountId: string, passcode = "") => {
  if (passcode) {
    return await DesktopService.extractWithPasscode(url, accountId, passcode);
  }
  return await DesktopService.extract(url, accountId);
};

export const listShareDirectory = async (
  url: string,
  accountId: string,
  passcode: string,
  parentId: string,
  page: number,
) => {
  return await DesktopService.listShareDirectory(url, accountId, passcode, parentId, page);
};

export const fetchPreviewBase64 = async (imgUrl: string, siteId: string) => {
  return await DesktopService.fetchPreviewBase64(imgUrl, siteId);
};

export const verifyLofterCollectionImages = (url: string, accountId: string, requestId: string) =>
  DesktopService.verifyLofterCollectionImages(url, accountId, requestId);

export const cancelLofterCollectionImages = (requestId: string) =>
  DesktopService.cancelLofterCollectionImages(requestId);
