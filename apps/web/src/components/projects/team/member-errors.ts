import { ApiErrorCode, getApiErrorCode } from "@/lib/api-error";

type KeyByCode = Partial<Record<string, string>>;

const ROLE_ERRORS: KeyByCode = {
	[ApiErrorCode.Forbidden]: "roleForbidden",
	[ApiErrorCode.RoleNotAttachable]: "roleNotFound",
	[ApiErrorCode.RoleNotFound]: "roleNotFound",
};

const ADD: KeyByCode = {
	...ROLE_ERRORS,
	[ApiErrorCode.ProjectMemberAlreadyAdded]: "alreadyAdded",
	[ApiErrorCode.ProjectAgentNotInvitable]: "agentNotInvitable",
	[ApiErrorCode.AgentProjectNotAllowed]: "agentNotAllowed",
};

const CHANGE_ROLES: KeyByCode = {
	...ROLE_ERRORS,
	[ApiErrorCode.ProjectMemberNotFound]: "memberNotFound",
};

const keyIn = (map: KeyByCode, err: unknown) => map[getApiErrorCode(err) ?? ""];

/** The translation key (projects namespace) for why a member of a project or a
 *  project group could not be added. */
export const addMemberErrorKey = (err: unknown) =>
	`team.addMemberDialog.errors.${keyIn(ADD, err) ?? "addFailed"}`;

/** The same for a change of a member's roles. */
export const memberRolesErrorKey = (err: unknown) =>
	`team.roleChip.errors.${keyIn(CHANGE_ROLES, err) ?? "changeFailed"}`;
