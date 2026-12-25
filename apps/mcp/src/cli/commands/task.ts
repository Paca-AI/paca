import { comment } from "./task-comment.js";
import { create } from "./task-create.js";
import { list } from "./task-list.js";
import { update } from "./task-update.js";
import { view } from "./task-view.js";

export const task = {
	list,
	view,
	create,
	update,
	edit: { ...update, summary: "The same as task update" },
	comment,
};
