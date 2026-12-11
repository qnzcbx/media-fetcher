import { AppService } from "../mygo";

export const extractMedia = async (url: string, accountId: string, passcode = "") => {
  if (passcode) {
    return await AppService.extractWithPasscode(url, accountId, passcode);
  }
  return await AppService.extract(url, accountId);
};

export const listShareDirectory = async (
  url: string,
  accountId: string,
  passcode: string,
  parentId: string,
  page: number,
) => {
  return await AppService.listShareDirectory(url, accountId, passcode, parentId, page);
};

export const fetchPreviewBase64 = async (imgUrl: string, siteId: string) => {
  return await AppService.fetchPreviewBase64(imgUrl, siteId);
};

export const verifyLofterCollectionImages = (url: string, accountId: string, requestId: string) =>
  AppService.verifyLofterCollectionImages(url, accountId, requestId);

export const cancelLofterCollectionImages = (requestId: string) =>
  AppService.cancelLofterCollectionImages(requestId);
