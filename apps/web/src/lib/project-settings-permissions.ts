export function canEditProjectSettings(
	_hasGlobalWritePermission: boolean,
	hasProjectWritePermission: boolean,
): boolean {
	return hasProjectWritePermission;
}
