// Command diagrams draws every diagram in docs/diagrams. Run it after changing a drawing, and with -check in CI.
//
// A diagram is two functions: the wide one places things by hand on a canvas 960 wide, and the one for a phone writes
// the same content from top to bottom. The look, the layout check and what each colour means come from the package
// tools/draw of argus-knowledge-base.
package main

import "github.com/gstamatakis95/argus-knowledge-base/tools/draw"

// Short names for what every drawing uses.
type (
	canvas = draw.Canvas
	phone  = draw.Phone
	pt     = draw.Point
)

// book lists every diagram by file name.
var book = draw.Book{
	"overview":        {Wide: overview, Phone: overviewPhone},
	"service-adds":    {Wide: serviceAdds, Phone: serviceAddsPhone},
	"two-repos":       {Wide: twoRepos, Phone: twoReposPhone},
	"one-request":     {Wide: oneRequest, Phone: oneRequestPhone},
	"write-to-search": {Wide: writeToSearch, Phone: writeToSearchPhone},
	"local-and-cloud": {Wide: localAndCloud, Phone: localAndCloudPhone},
	"upload":          {Wide: upload, Phone: uploadPhone},
	"fair-queue":      {Wide: fairQueue, Phone: fairQueuePhone},
	"sign-in":         {Wide: signIn, Phone: signInPhone},
	"two-engines":     {Wide: twoEngines, Phone: twoEnginesPhone},
	"who-asks":        {Wide: whoAsks, Phone: whoAsksPhone},
	"telemetry":       {Wide: telemetry, Phone: telemetryPhone},
	"dashboards":      {Wide: dashboards, Phone: dashboardsPhone},
	"stacks":          {Wide: stacks, Phone: stacksPhone},
	"deployment":      {Wide: deployment, Phone: deploymentPhone},
	"new-core":        {Wide: newCore, Phone: newCorePhone},
	"front-door":      {Wide: frontDoor, Phone: frontDoorPhone},
	"credentials":     {Wide: credentials, Phone: credentialsPhone},
	"organization":    {Wide: organization, Phone: organizationPhone},
	"network":         {Wide: network, Phone: networkPhone},
	"secrets":         {Wide: secrets, Phone: secretsPhone},
	"kubernetes":      {Wide: kubernetes, Phone: kubernetesPhone},
	"alarm":           {Wide: alarm, Phone: alarmPhone},
	"checks":          {Wide: checks, Phone: checksPhone},
	"wiki-tap":        {Wide: wikiTap, Phone: wikiTapPhone},
	"follow-ups":      {Wide: followUps, Phone: followUpsPhone},
	"proposal-life":   {Wide: proposalLife, Phone: proposalLifePhone},
	"model-gateway":   {Wide: modelGateway, Phone: modelGatewayPhone},
	"pull-request":    {Wide: pullRequest, Phone: pullRequestPhone},
}

// main draws the book.
func main() { book.Main("docs/diagrams", ".") }
