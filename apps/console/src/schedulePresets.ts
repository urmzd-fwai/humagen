import type { SchedulePreset } from "../../../packages/client/src/generated/types.ts";
import { call, type ScheduleView } from "./api.ts";

/*
 * The schedules a person makes with one press (RFC 0019), in the server's
 * words: a project's Weekly Update, or the reader's own Weekly Brief. Each is
 * a whole schedule that POST /api/v1/schedules takes as it is, made only when
 * the person presses Create Schedule. Only the pages that offer them read
 * this, so Home does not load it.
 */

export type { SchedulePreset };

/**
 * The schedules, with the presets the reader may make: their Weekly Brief,
 * or with `project` ("" for the workspace) that project's Weekly Update, each
 * left out once made. A project's list is narrowed here too, for a server
 * that does not filter by project, and an older server's answer offers none.
 */
export function scheduleList(
  project?: string,
): Promise<{ schedules: ScheduleView[]; presets: SchedulePreset[] }> {
  const path =
    project === undefined
      ? "/api/v1/schedules"
      : `/api/v1/schedules?${new URLSearchParams({ project: project === "" ? "~" : project })}`;
  return call<{ schedules: ScheduleView[]; presets?: SchedulePreset[] }>("GET", path).then((r) => ({
    schedules:
      project === undefined
        ? r.schedules
        : r.schedules.filter((s) => (s.project === "~" ? "" : (s.project ?? "")) === project),
    presets: r.presets ?? [],
  }));
}
