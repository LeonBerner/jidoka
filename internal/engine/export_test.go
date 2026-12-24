package engine

import "github.com/dbos-inc/dbos-transact-golang/dbos"

// The tests of DBOS itself need what is here. It goes when DBOS goes.

var NewDurableIn = newDurable

func (d *Durable) Client() dbos.Context { return d.client }

func (d *Durable) WorkflowEnded(jobID, workflowID string) {
	d.ending <- ending{jobID: jobID, workflowID: workflowID}
}

func (d *Durable) WakeJob(jobID string) { d.wake(jobID) }
