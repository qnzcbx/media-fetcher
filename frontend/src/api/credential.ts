import { DesktopService } from "../mygo";

export const getAccounts = async () => {
  return await DesktopService.getAccounts();
};

export const generateBiliQRCode = async () => {
  return await DesktopService.generateBiliQRCode();
};

export const pollBiliQRCode = async (key: string) => {
  return await DesktopService.pollBiliQRCode(key);
};

export const generateQuarkQRCode = async () => {
  return await DesktopService.generateQuarkQRCode();
};

export const pollQuarkQRCode = async (key: string) => {
  return await DesktopService.pollQuarkQRCode(key);
};

export const generateBaiduQRCode = async () => {
  return await DesktopService.generateBaiduQRCode();
};

export const pollBaiduQRCode = async (key: string) => {
  return await DesktopService.pollBaiduQRCode(key);
};

export const generateXunleiQRCode = async () => {
  return await DesktopService.generateXunleiQRCode();
};

export const pollXunleiQRCode = async (key: string) => {
  return await DesktopService.pollXunleiQRCode(key);
};

export const logoutAccount = (siteId: string, accountId: string) => DesktopService.logoutAccount(siteId, accountId);
