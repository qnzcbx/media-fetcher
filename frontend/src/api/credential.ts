import { AppService } from "../mygo";

export const getAccounts = async () => {
  return await AppService.getAccounts();
};

export const generateBiliQRCode = async () => {
  return await AppService.generateBiliQRCode();
};

export const pollBiliQRCode = async (key: string) => {
  return await AppService.pollBiliQRCode(key);
};

export const generateQuarkQRCode = async () => {
  return await AppService.generateQuarkQRCode();
};

export const pollQuarkQRCode = async (key: string) => {
  return await AppService.pollQuarkQRCode(key);
};

export const generateBaiduQRCode = async () => {
  return await AppService.generateBaiduQRCode();
};

export const pollBaiduQRCode = async (key: string) => {
  return await AppService.pollBaiduQRCode(key);
};

export const generateXunleiQRCode = async () => {
  return await AppService.generateXunleiQRCode();
};

export const pollXunleiQRCode = async (key: string) => {
  return await AppService.pollXunleiQRCode(key);
};

export const logoutAccount = (siteId: string, accountId: string) => AppService.logoutAccount(siteId, accountId);
