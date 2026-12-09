package types

import (
	"encoding/json"
	"testing"
)

func TestPersonalSkillQueueDoesNotBorrowKnowledgeWorkers(t *testing.T) {
	queue, ok := QueueForTaskType(TypePersonalSkillBuild)
	if !ok || queue != QueuePersonalSkills {
		t.Fatal("personal build task has no dedicated queue")
	}
	for _, pool := range []string{WorkerPoolCore, WorkerPoolPostProcess, WorkerPoolEnrichment, WorkerPoolMaintenance, WorkerPoolWiki} {
		if QueueWeightsForPool(pool)[QueuePersonalSkills] != 0 {
			t.Fatal("personal builds consume existing worker capacity", pool)
		}
	}
	if QueueWeightsForSharedPool()[QueuePersonalSkills] != 0 || QueueWeightsForPool(WorkerPoolPersonalSkills)[QueuePersonalSkills] != 1 {
		t.Fatal("personal build capacity is not isolated")
	}
	body, err := json.Marshal(PersonalSkillBuildPayload{TaskID: "server-task"})
	if err != nil || string(body) != `{"task_id":"server-task"}` {
		t.Fatal("queue payload must contain only the server task ID", err)
	}
}
