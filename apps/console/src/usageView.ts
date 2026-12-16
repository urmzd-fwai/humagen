/** What the Usage page shows: how many days, one day picked from them, and as a chart or a table. */
export type UsageView = { days: 7 | 14 | 30; day?: string; display: "chart" | "table" };
/** The Usage page as it opens. It lives here so its address is read without loading the page. */
export const defaultUsageView: UsageView = { days: 14, display: "chart" };
