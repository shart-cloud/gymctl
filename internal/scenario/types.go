package scenario

type Exercise struct {
	APIVersion string       `yaml:"apiVersion"`
	Kind       string       `yaml:"kind"`
	Metadata   ExerciseMeta `yaml:"metadata"`
	Spec       ExerciseSpec `yaml:"spec"`
}

type ExerciseMeta struct {
	Name        string `yaml:"name"`
	Title       string `yaml:"title"`
	Track       string `yaml:"track"`
	Week        int    `yaml:"week,omitempty"`
	Order       int    `yaml:"order,omitempty"`
	GXObjective string `yaml:"gxObjective,omitempty"`
}

// DisplayTitle returns the human title, falling back to the name slug.
func (m ExerciseMeta) DisplayTitle() string {
	if m.Title != "" {
		return m.Title
	}
	return m.Name
}

type ExerciseSpec struct {
	Adaptive             bool            `yaml:"adaptive,omitempty" json:"adaptive,omitempty"`
	Difficulty           string          `yaml:"difficulty"`
	EstimatedTime        string          `yaml:"estimatedTime,omitempty"`
	Points               int             `yaml:"points,omitempty"`
	ImplementationStatus string          `yaml:"implementationStatus,omitempty"`
	Description          string          `yaml:"description"`
	LearningOutcomes     []string        `yaml:"learningOutcomes,omitempty"`
	Skills               []string        `yaml:"skills,omitempty" json:"skills,omitempty"`
	Tags                 []string        `yaml:"tags,omitempty"`
	Prerequisites        []string        `yaml:"prerequisites,omitempty"`
	Environment          EnvironmentSpec `yaml:"environment"`
	Generator            *GeneratorSpec  `yaml:"generator,omitempty"`
	Answers              *AnswerSpec     `yaml:"answers,omitempty"`
	Checks               []Check         `yaml:"checks,omitempty"`
	Hints                []Hint          `yaml:"hints"`
	SuccessMessage       string          `yaml:"successMessage,omitempty"`
	References           []Reference     `yaml:"references,omitempty"`
	JerryDialog          *JerryDialog    `yaml:"jerryDialog,omitempty"`
	Brief                *Brief          `yaml:"brief,omitempty"`
}

// JerryDialog holds trigger-keyed voice lines from Jerry.
type JerryDialog struct {
	OnStart     string `yaml:"onStart,omitempty"`
	OnCheckFail string `yaml:"onCheckFail,omitempty"`
	OnCheckPass string `yaml:"onCheckPass,omitempty"`
	OnHintUsed  string `yaml:"onHintUsed,omitempty"`
	OnComplete  string `yaml:"onComplete,omitempty"`
}

// Brief is the optional incident brief for an exercise. When present it
// overrides the title (Summary) and body (Description) shown in the exercise
// brief; when absent, the brief falls back to metadata.title and spec.description.
type Brief struct {
	Summary     string `yaml:"summary"`
	Description string `yaml:"description,omitempty"`
}

type EnvironmentSpec struct {
	Type        string            `yaml:"type"`
	Kubernetes  *KubernetesSpec   `yaml:"kubernetes,omitempty"`
	Docker      *DockerSpec       `yaml:"docker,omitempty"`
	CustomSetup []CustomSetupStep `yaml:"customSetup,omitempty"`
}

type KubernetesSpec struct {
	CreateCluster  *bool                `yaml:"createCluster,omitempty"`
	Provider       string               `yaml:"provider,omitempty"`
	KindConfig     string               `yaml:"kindConfig,omitempty"`
	Kind           *KindProviderSpec    `yaml:"kind,omitempty"`
	Vagrant        *VagrantProviderSpec `yaml:"vagrant,omitempty"`
	Namespace      string               `yaml:"namespace,omitempty"`
	SetupManifests []string             `yaml:"setupManifests,omitempty"`
	WaitFor        []WaitCondition      `yaml:"waitFor,omitempty"`
}

type KindProviderSpec struct {
	ClusterName string `yaml:"clusterName,omitempty"`
	Config      string `yaml:"config,omitempty"`
}

type VagrantProviderSpec struct {
	Backend           string                `yaml:"backend,omitempty"`
	BootstrapMode     string                `yaml:"bootstrapMode,omitempty"`
	Box               string                `yaml:"box,omitempty"`
	KubernetesVersion string                `yaml:"kubernetesVersion,omitempty"`
	PodCIDR           string                `yaml:"podCIDR,omitempty"`
	ServiceCIDR       string                `yaml:"serviceCIDR,omitempty"`
	CNI               string                `yaml:"cni,omitempty"`
	SSHUser           string                `yaml:"sshUser,omitempty"`
	Bootstrap         *bool                 `yaml:"bootstrap,omitempty"`
	Preinstall        VagrantPreinstallSpec `yaml:"preinstall,omitempty"`
	Topology          VagrantTopologySpec   `yaml:"topology,omitempty"`
	Network           VagrantNetworkSpec    `yaml:"network,omitempty"`
	Resources         VagrantResourcesSpec  `yaml:"resources,omitempty"`
}

type VagrantPreinstallSpec struct {
	InstallContainerd         *bool `yaml:"installContainerd,omitempty"`
	InstallKubernetesPackages *bool `yaml:"installKubernetesPackages,omitempty"`
	ConfigureKernelNetworking *bool `yaml:"configureKernelNetworking,omitempty"`
}

type VagrantTopologySpec struct {
	ControlPlanes int `yaml:"controlPlanes,omitempty"`
	Workers       int `yaml:"workers,omitempty"`
}

type VagrantNetworkSpec struct {
	PrivateCIDR string `yaml:"privateCidr,omitempty"`
}

type VagrantMachineResources struct {
	CPUs     int `yaml:"cpus,omitempty"`
	MemoryMB int `yaml:"memoryMb,omitempty"`
}

type VagrantResourcesSpec struct {
	ControlPlane VagrantMachineResources `yaml:"controlPlane,omitempty"`
	Worker       VagrantMachineResources `yaml:"worker,omitempty"`
}

type WaitCondition struct {
	Resource  string `yaml:"resource"`
	Condition string `yaml:"condition"`
	Timeout   string `yaml:"timeout,omitempty"`
}

type DockerSpec struct {
	ComposeFile string            `yaml:"composeFile,omitempty"`
	Containers  []DockerContainer `yaml:"containers,omitempty"`
	CopyFiles   []CopyFile        `yaml:"copyFiles,omitempty"`
}

type DockerContainer struct {
	Name  string   `yaml:"name"`
	Build string   `yaml:"build,omitempty"`
	Image string   `yaml:"image,omitempty"`
	Ports []string `yaml:"ports,omitempty"`
}

type CopyFile struct {
	From string `yaml:"from"`
	To   string `yaml:"to"`
}

type Check struct {
	Name           string            `yaml:"name"`
	Type           string            `yaml:"type"`
	Resource       string            `yaml:"resource,omitempty"`
	Namespace      string            `yaml:"namespace,omitempty"`
	Jsonpath       string            `yaml:"jsonpath,omitempty"`
	Operator       string            `yaml:"operator,omitempty"`
	Value          interface{}       `yaml:"value,omitempty"`
	ValueType      string            `yaml:"valueType,omitempty"`
	Condition      string            `yaml:"condition,omitempty"`
	Status         string            `yaml:"status,omitempty"`
	Timeout        string            `yaml:"timeout,omitempty"`
	Script         string            `yaml:"script,omitempty"`
	Selector       string            `yaml:"selector,omitempty"`
	Node           string            `yaml:"node,omitempty"`
	Container      string            `yaml:"container,omitempty"`
	Command        []string          `yaml:"command,omitempty"`
	ExpectExitCode *int              `yaml:"expectExitCode,omitempty"`
	ExpectOutput   *ExpectOutput     `yaml:"expectOutput,omitempty"`
	Image          string            `yaml:"image,omitempty"`
	Property       string            `yaml:"property,omitempty"`
	URL            string            `yaml:"url,omitempty"`
	Method         string            `yaml:"method,omitempty"`
	ExpectStatus   *int              `yaml:"expectStatus,omitempty"`
	ExpectBody     *ExpectBody       `yaml:"expectBody,omitempty"`
	Headers        map[string]string `yaml:"headers,omitempty"`
	Path           string            `yaml:"path,omitempty"`
	Check          string            `yaml:"check,omitempty"`
	Recursive      *bool             `yaml:"recursive,omitempty"`
	Exists         *bool             `yaml:"exists,omitempty"`
	ShouldExist    *bool             `yaml:"shouldExist,omitempty"`
}

type ExpectOutput struct {
	Contains    string `yaml:"contains,omitempty"`
	NotContains string `yaml:"notContains,omitempty"`
	Regex       string `yaml:"regex,omitempty"`
}

type ExpectBody struct {
	Contains    string `yaml:"contains,omitempty"`
	NotContains string `yaml:"notContains,omitempty"`
	Regex       string `yaml:"regex,omitempty"`
}

type Hint struct {
	Cost    int    `yaml:"cost"`
	File    string `yaml:"file,omitempty"`
	Content string `yaml:"content,omitempty"`
}

type Reference struct {
	Title string `yaml:"title"`
	URL   string `yaml:"url"`
}

type CustomSetupStep struct {
	Type      string        `yaml:"type"`
	Script    string        `yaml:"script,omitempty"`
	NodeExec  *NodeExecSpec `yaml:"nodeExec,omitempty"`
	Condition string        `yaml:"condition,omitempty"`
	Timeout   string        `yaml:"timeout,omitempty"`
}

type NodeExecSpec struct {
	Node    string `yaml:"node"`
	User    string `yaml:"user,omitempty"`
	Script  string `yaml:"script,omitempty"`
	Timeout string `yaml:"timeout,omitempty"`
}

// GeneratorSpec configures just-in-time procedural artifact generation.
// It supports either an external command ("command" mode) or an offline
// declarative seeded variation spec ("declarative" mode via Variants).
type GeneratorSpec struct {
	Mode           string       `yaml:"mode,omitempty"`
	Command        []string     `yaml:"command,omitempty"`
	AnswerKey      string       `yaml:"answerKey,omitempty"`
	FallbackStatic *bool        `yaml:"fallbackStatic,omitempty"`
	Timeout        string       `yaml:"timeout,omitempty"`
	Variants       *VariantSpec `yaml:"variants,omitempty"`
}

// VariantSpec defines offline declarative seeded variations for local exercises.
type VariantSpec struct {
	Choices   []VariantChoice   `yaml:"choices"`
	Artifacts []VariantArtifact `yaml:"artifacts"`
	AnswerKey map[string]any    `yaml:"answerKey,omitempty"`
}

// VariantChoice defines one seeded author-defined parameter choice.
type VariantChoice struct {
	Name   string           `yaml:"name"`
	Values []any            `yaml:"values,omitempty"`
	Range  *VariantIntRange `yaml:"range,omitempty"`
	Count  *int             `yaml:"count,omitempty"`
}

// VariantIntRange defines an inclusive stepped integer range [Min, Max].
type VariantIntRange struct {
	Min  int64  `yaml:"min"`
	Max  int64  `yaml:"max"`
	Step *int64 `yaml:"step,omitempty"`
}

// VariantArtifact defines a templated learner artifact written to workspace artifacts/.
type VariantArtifact struct {
	Path         string `yaml:"path"`
	Template     string `yaml:"template,omitempty"`
	TemplateFile string `yaml:"templateFile,omitempty"`
}

// AnswerSpec declares structured student answers graded declaratively against
// a private answer key JSON file or literal expected values.
type AnswerSpec struct {
	File      string        `yaml:"file,omitempty"`
	Format    string        `yaml:"format,omitempty"`
	AnswerKey string        `yaml:"answerKey,omitempty"`
	Fields    []AnswerField `yaml:"fields"`
}

type AnswerField struct {
	Skill           string   `yaml:"skill,omitempty" json:"skill,omitempty"`
	BuildsOn        string   `yaml:"buildsOn,omitempty" json:"buildsOn,omitempty"`
	FocusCue        string   `yaml:"focusCue,omitempty" json:"focusCue,omitempty"`
	Key             string   `yaml:"key"`
	Prompt          string   `yaml:"prompt,omitempty"`
	Type            string   `yaml:"type,omitempty"`
	FilePath        string   `yaml:"filePath,omitempty"`
	CaseInsensitive bool     `yaml:"caseInsensitive,omitempty"`
	Tolerance       *float64 `yaml:"tolerance,omitempty"`
	// TolerancePercent allows a number answer within this percentage of the
	// expected value, so a regenerated answer key keeps the same leniency.
	TolerancePercent *float64 `yaml:"tolerancePercent,omitempty"`
	// Contains passes a text answer that contains the expected value, for
	// answers such as payloads that learners quote with surrounding text.
	Contains  bool   `yaml:"contains,omitempty"`
	Separator string `yaml:"separator,omitempty"`
	// Choices makes a "choice" field multiple choice. The learner answers with
	// a choice's key (A, B, ...), its value or its text.
	Choices []AnswerChoice `yaml:"choices,omitempty"`
	// Distractors builds a "choice" field's options at start time from the
	// generated answer key instead of a fixed Choices list.
	Distractors *AnswerDistractors `yaml:"distractors,omitempty"`
	Expect      *AnswerExpect      `yaml:"expect,omitempty"`
	// Grader grades a text answer by running a command instead of comparing
	// it with Expect. A field has one or the other.
	Grader *AnswerGrader `yaml:"grader,omitempty" json:"grader,omitempty"`
}

// AnswerGrader runs a command to grade one answer, for answers that are
// correct by what they do (a filter, a rule) rather than by their text.
//
// Command is an argument list, run without a shell from the task directory.
// ${PACK_DIR}, ${TASK_DIR}, ${GYM_WORKDIR} and ${GYM_ARTIFACTS} are expanded
// in it; the learner's value never is. The command reads the value from
// $GYM_ANSWER_VALUE. Exit status 0 passes, 1 fails, and anything else means
// the answer could not be graded. The first line of standard output is shown
// to the learner as the reason.
type AnswerGrader struct {
	Command []string `yaml:"command" json:"command"`
	// Timeout is a Go duration, 30s when unset and at most 5m.
	Timeout string `yaml:"timeout,omitempty" json:"timeout,omitempty"`
}

// AnswerDistractors makes the wrong options of a generated multiple-choice
// field. FromKey is a jq expression over the answer key that yields wrong
// values (a list or one value); when it is empty or yields too few, gymctl
// adds values of the same kind found elsewhere in the key (other IPs) and
// near misses (an int off by a little, an address in the same /24).
type AnswerDistractors struct {
	FromKey string `yaml:"fromKey,omitempty"`
	// Count is how many wrong options to show, 3 when unset.
	Count int `yaml:"count,omitempty"`
}

// AnswerChoice is one option of a multiple-choice answer field. Value is what
// the answer key holds for this option (for example "syn"); when empty, the
// expected value is matched against Key and Text.
type AnswerChoice struct {
	Key   string `yaml:"key"`
	Text  string `yaml:"text"`
	Value string `yaml:"value,omitempty"`
}

type AnswerExpect struct {
	FromKey string      `yaml:"fromKey,omitempty"`
	Value   interface{} `yaml:"value,omitempty"`
}
