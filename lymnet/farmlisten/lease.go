// lease.go is the client of a farm listener's unix socket: a lease of slots on the farm and the runs under it.

package farmlisten

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"sync"

	"github.com/Knatte18/lymnet/farmwire"
)

// FarmRefusal is a farm lease that was turned down, whether before the grant or before its run started.
type FarmRefusal struct {
	// Reason is why, as the side that refused put it.
	Reason string
}

// Error implements error.
func (r *FarmRefusal) Error() string {
	return "farmlisten: the farm lease was refused: " + r.Reason
}

// FarmLease is a grant of slots on the farm, which runs a tree and its commands, and then any follow-up run.
// The farm holds the slots until Release is called, a run ends with no result or the context of a run ends.
// It is not safe for concurrent use, except that Release may be called while Run runs.
type FarmLease struct {
	conn net.Conn
	// close closes conn once, and returns that one result to every caller.
	close   func() error
	encoder *json.Encoder
	decoder *json.Decoder
	answer  farmwire.LeaseAnswer
	// sendErr is why a send failed, nil while every one went out.
	sendErr error
}

// RequestFarmLease asks the farm listener on socket for the slots request names, and waits for the answer.
// The request may be queued on the farm meanwhile.
// A refused request returns a *FarmRefusal.
// A ctx that ends cancels the request and returns ctx's error.
func RequestFarmLease(ctx context.Context, socket string, request farmwire.LeaseRequest) (*FarmLease, error) {
	var dialer net.Dialer
	conn, err := dialer.DialContext(ctx, "unix", socket)
	if err != nil {
		return nil, fmt.Errorf("farmlisten: dial the farm listener: %w", err)
	}
	lease := &FarmLease{
		conn: conn, close: sync.OnceValue(conn.Close),
		encoder: json.NewEncoder(conn), decoder: json.NewDecoder(conn),
	}
	stop := context.AfterFunc(ctx, func() { lease.close() })
	answer, err := lease.ask(request)
	if !stop() {
		return nil, ctx.Err()
	}
	if err != nil {
		lease.close()
		return nil, err
	}
	if !answer.Granted {
		lease.close()
		return nil, &FarmRefusal{Reason: answer.Refusal}
	}
	lease.answer = answer
	return lease, nil
}

// ask sends request and returns the answer to it.
func (l *FarmLease) ask(request farmwire.LeaseRequest) (farmwire.LeaseAnswer, error) {
	if err := l.send(farmwire.SocketMessage{Kind: farmwire.FrameLeaseRequest, LeaseRequest: &request}); err != nil {
		return farmwire.LeaseAnswer{}, fmt.Errorf("farmlisten: send the farm lease request: %w", err)
	}
	var message farmwire.SocketMessage
	if err := l.decoder.Decode(&message); err != nil {
		return farmwire.LeaseAnswer{}, fmt.Errorf("farmlisten: read the farm lease answer: %w", err)
	}
	if message.Kind != farmwire.FrameLeaseAnswer || message.LeaseAnswer == nil {
		return farmwire.LeaseAnswer{}, fmt.Errorf("farmlisten: the farm listener answered a lease request with a message of kind %d", message.Kind)
	}
	return *message.LeaseAnswer, nil
}

// Answer returns the grant: the slots, the farm's machine name and the directory on it the tree is unpacked into.
func (l *FarmLease) Answer() farmwire.LeaseAnswer {
	return l.answer
}

// Release gives the lease up, which ends a run still under it.
func (l *FarmLease) Release() error {
	return l.close()
}

// FarmResultsReceiver is an output of FarmLease.Run that takes the run's results file.
// The file arrives as chunks in order from offset 0, the last marked, all before Run returns the run's result.
type FarmResultsReceiver interface {
	// ReceiveResults takes one chunk of the file.
	// An error ends the run, and Run returns it as the output's error.
	ReceiveResults(chunk farmwire.ResultsChunk) error
}

// FarmWrittenReceiver is an output of FarmLease.Run that takes the files the run's commands wrote in its tree.
// Each file arrives as chunks in order from offset 0, the last marked, all before Run returns the run's result.
type FarmWrittenReceiver interface {
	// ReceiveWritten takes one chunk of one file.
	// An error ends the run, and Run returns it as the output's error.
	ReceiveWritten(chunk farmwire.WrittenChunk) error
}

// farmRunEnd is how the listener's side of a run ended; its zero value is a connection that just ended.
type farmRunEnd struct {
	result  *farmwire.RunResult
	refusal *FarmRefusal
	// lost says the listener reported that the run ended with no result.
	lost      bool
	outputErr error
}

// Run starts request under the lease with the tree that tree writes.
// It copies the run's output to output and returns the farm's result with true.
// A run whose request asks for its results file receives it ahead of the result.
// An output that implements FarmResultsReceiver takes the file; any other output drops its chunks.
// The files a run's commands wrote in its tree arrive ahead of the result too.
// An output that implements FarmWrittenReceiver takes them; any other output drops them.
// It reports false with no error for a run that ended with no result.
// A *FarmRefusal says the lease was withdrawn before the run started.
// An error of tree's own is returned as it is, with no result.
// A ctx that ends gives the run up and returns ctx's error.
// A run that ended with a result leaves the lease held, so a further Run runs a follow-up on its slots;
// any other end of a run ends the lease too.
func (l *FarmLease) Run(
	ctx context.Context, request farmwire.RunRequest, tree func(io.Writer) error, output io.Writer,
) (farmwire.RunResult, bool, error) {
	stop := context.AfterFunc(ctx, func() { l.close() })
	defer stop()
	// The socket is read while the tree is written, so a refusal that arrives meanwhile ends the writing.
	ended := make(chan farmRunEnd, 1)
	go func() { ended <- l.receive(output) }()

	err := l.upload(request, tree)
	if err != nil && l.sendErr == nil {
		// The failure is tree's own, so nothing but this close ends the run.
		l.close()
	}
	end := <-ended
	switch {
	case end.refusal != nil:
		return farmwire.RunResult{}, false, end.refusal
	case end.result != nil:
		return *end.result, true, nil
	case ctx.Err() != nil:
		return farmwire.RunResult{}, false, ctx.Err()
	case end.outputErr != nil:
		return farmwire.RunResult{}, false, fmt.Errorf("farmlisten: write the farm run's output: %w", end.outputErr)
	case err != nil && !end.lost:
		return farmwire.RunResult{}, false, err
	}
	return farmwire.RunResult{}, false, nil
}

// upload sends the run request, the tree and the end of the tree.
func (l *FarmLease) upload(request farmwire.RunRequest, tree func(io.Writer) error) error {
	if err := l.send(farmwire.SocketMessage{Kind: farmwire.FrameRunStart, RunRequest: &request}); err != nil {
		return fmt.Errorf("farmlisten: send the farm run request: %w", err)
	}
	if err := tree(farmTreeWriter{l}); err != nil {
		return err
	}
	if err := l.send(farmwire.SocketMessage{Kind: farmwire.FrameRunEnd}); err != nil {
		return fmt.Errorf("farmlisten: end the farm run's tree: %w", err)
	}
	return nil
}

// receive copies the run's output to output until the run ends.
// It closes the connection unless the run ended with a result, which leaves the lease held.
func (l *FarmLease) receive(output io.Writer) farmRunEnd {
	end := l.readRun(output)
	if end.result == nil {
		l.close()
	}
	return end
}

// readRun copies the run's output to output until the run ends, and returns how it ended.
// It hands the run's results and written chunks to output when output takes them.
func (l *FarmLease) readRun(output io.Writer) farmRunEnd {
	receiver, takesResults := output.(FarmResultsReceiver)
	writtenReceiver, takesWritten := output.(FarmWrittenReceiver)
	for {
		var message farmwire.SocketMessage
		if err := l.decoder.Decode(&message); err != nil {
			return farmRunEnd{}
		}
		switch message.Kind {
		case farmwire.FrameRunData:
			if _, err := output.Write(message.Data); err != nil {
				return farmRunEnd{outputErr: err}
			}
		case farmwire.FrameResultsChunk:
			if takesResults && message.ResultsChunk != nil {
				if err := receiver.ReceiveResults(*message.ResultsChunk); err != nil {
					return farmRunEnd{outputErr: err}
				}
			}
		case farmwire.FrameWrittenChunk:
			if takesWritten && message.WrittenChunk != nil {
				if err := writtenReceiver.ReceiveWritten(*message.WrittenChunk); err != nil {
					return farmRunEnd{outputErr: err}
				}
			}
		case farmwire.FrameRunEnd:
			return farmRunEnd{result: message.RunResult}
		case farmwire.FrameRunCancel:
			return farmRunEnd{lost: true}
		case farmwire.FrameLeaseAnswer:
			if message.LeaseAnswer != nil && !message.LeaseAnswer.Granted {
				return farmRunEnd{refusal: &FarmRefusal{Reason: message.LeaseAnswer.Refusal}}
			}
		}
	}
}

// send sends message under this build's protocol version.
func (l *FarmLease) send(message farmwire.SocketMessage) error {
	message.Protocol = farmwire.ProtocolVersion
	if err := l.encoder.Encode(message); err != nil {
		l.sendErr = err
		return err
	}
	return nil
}

// farmTreeWriter sends what is written to it as pieces of a lease's tree.
type farmTreeWriter struct{ lease *FarmLease }

// Write implements io.Writer, in pieces of at most farmwire.MaxFrameBytes.
func (w farmTreeWriter) Write(p []byte) (int, error) {
	written := 0
	for written < len(p) {
		piece := p[written:min(written+farmwire.MaxFrameBytes, len(p))]
		if err := w.lease.send(farmwire.SocketMessage{Kind: farmwire.FrameRunData, Data: piece}); err != nil {
			return written, err
		}
		written += len(piece)
	}
	return written, nil
}
