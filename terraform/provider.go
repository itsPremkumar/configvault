// Terraform Provider for ConfigVault
// This is a scaffold for a Terraform provider that manages ConfigVault configs
// through the ConfigVault API.
//
// Production implementation would use the official terraform-plugin-go SDK.
package terraform

import (
	"fmt"
	"net/http"
	"time"
)

// ConfigVaultClient communicates with the ConfigVault server.
type ConfigVaultClient struct {
	BaseURL string
	Token   string
	client  *http.Client
}

// NewClient creates a new ConfigVault client for Terraform.
func NewClient(baseURL, token string) *ConfigVaultClient {
	return &ConfigVaultClient{
		BaseURL: baseURL,
		Token:   token,
		client:  &http.Client{Timeout: 30 * time.Second},
	}
}

// ConfigResource represents a ConfigVault config in Terraform.
type ConfigResource struct {
	Path      string            `tfsdk:"path"`
	Value     string            `tfsdk:"value"`
	IsSecret  bool              `tfsdk:"is_secret"`
	Metadata  map[string]string `tfsdk:"metadata"`
	User      string            `tfsdk:"user"`
}

// ProviderConfig is the Terraform provider configuration.
type ProviderConfig struct {
	Endpoint string `tfsdk:"endpoint"`
	Token    string `tfsdk:"token"`
	Region   string `tfsdk:"region"`
}

// Validate checks if the provider configuration is valid.
func (p *ProviderConfig) Validate() error {
	if p.Endpoint == "" {
		return fmt.Errorf("provider endpoint is required")
	}
	return nil
}

// Schema returns the provider schema definition (for documentation).
func Schema() map[string]interface{} {
	return map[string]interface{}{
		"provider": map[string]interface{}{
			"endpoint": map[string]interface{}{
				"type":        "string",
				"required":    true,
				"description": "ConfigVault server URL",
			},
			"token": map[string]interface{}{
				"type":        "string",
				"optional":    true,
				"sensitive":   true,
				"description": "Auth token",
			},
			"region": map[string]interface{}{
				"type":        "string",
				"optional":    true,
				"description": "Replication region",
			},
		},
		"resource": map[string]interface{}{
			"configvault_secret": map[string]interface{}{
				"path": map[string]interface{}{
					"type":        "string",
					"required":    true,
					"description": "Config path",
				},
				"value": map[string]interface{}{
					"type":        "string",
					"required":    true,
					"sensitive":   true,
					"description": "Secret value",
				},
				"metadata": map[string]interface{}{
					"type":        "map[string]string",
					"optional":    true,
					"description": "Metadata tags",
				},
			},
			"configvault_config": map[string]interface{}{
				"path": map[string]interface{}{
					"type":        "string",
					"required":    true,
					"description": "Config path",
				},
				"value": map[string]interface{}{
					"type":        "string",
					"required":    true,
					"description": "Config value",
				},
			},
		},
		"data_source": map[string]interface{}{
			"configvault_secret": map[string]interface{}{
				"path": map[string]interface{}{
					"type":        "string",
					"required":    true,
					"description": "Config path to read",
				},
				"decrypt": map[string]interface{}{
					"type":        "bool",
					"optional":    true,
					"description": "Whether to decrypt the value",
				},
			},
		},
	}
}

// CRDDefinition returns the Kubernetes CustomResourceDefinition YAML.
func CRDDefinition() string {
	return `apiVersion: apiextensions.k8s.io/v1
kind: CustomResourceDefinition
metadata:
  name: configvaults.configvault.io
spec:
  group: configvault.io
  versions:
    - name: v1
      served: true
      storage: true
      schema:
        openAPIV3Schema:
          type: object
          properties:
            spec:
              type: object
              required: [path, value]
              properties:
                path:
                  type: string
                value:
                  type: string
                isSecret:
                  type: boolean
                  default: false
                region:
                  type: string
                  default: "local"
            status:
              type: object
              properties:
                version:
                  type: integer
                synced:
                  type: boolean
                lastSyncTime:
                  type: string
                  format: date-time
  scope: Namespaced
  names:
    plural: configvaults
    singular: configvault
    kind: ConfigVault
    shortNames:
      - cv
`
}

// K8sManifests returns Kubernetes manifests for deploying ConfigVault + operator.
func K8sManifests(namespace string) string {
	if namespace == "" {
		namespace = "configvault"
	}
	return fmt.Sprintf(`---
# Namespace
apiVersion: v1
kind: Namespace
metadata:
  name: %s
---
# ConfigVault server deployment
apiVersion: apps/v1
kind: Deployment
metadata:
  name: configvault-server
  namespace: %s
spec:
  replicas: 3
  selector:
    matchLabels:
      app: configvault
  template:
    metadata:
      labels:
        app: configvault
    spec:
      containers:
        - name: configvault
          image: itspremkumar/configvault:v1.0.0
          ports:
            - containerPort: 8080
          env:
            - name: CONFIGVAULT_ADDR
              value: ":8080"
            - name: CONFIGVAULT_REGION
              valueFrom:
                fieldRef:
                  fieldPath: metadata.labels['topology.kubernetes.io/zone']
            - name: CONFIGVAULT_ENCRYPT_KEY
              valueFrom:
                secretKeyRef:
                  name: configvault-key
                  key: encryption-key
          resources:
            requests:
              memory: "64Mi"
              cpu: "100m"
            limits:
              memory: "256Mi"
              cpu: "500m"
          readinessProbe:
            httpGet:
              path: /ready
              port: 8080
            initialDelaySeconds: 5
            periodSeconds: 10
---
# Service
apiVersion: v1
kind: Service
metadata:
  name: configvault
  namespace: %s
spec:
  selector:
    app: configvault
  ports:
    - port: 80
      targetPort: 8080
---
# Encryption key secret
apiVersion: v1
kind: Secret
metadata:
  name: configvault-key
  namespace: %s
type: Opaque
stringData:
  encryption-key: "REPLACE-WITH-32-BYTE-HEX-KEY"
---
# ConfigVault CRD instance example
apiVersion: configvault.io/v1
kind: ConfigVault
metadata:
  name: myapp-config
  namespace: default
spec:
  path: "myapp:database_url"
  value: "postgres://db.internal:5432/myapp"
  isSecret: false
`, namespace, namespace, namespace, namespace)
}

// OperatorLogic describes the Kubernetes operator reconciliation logic.
func OperatorLogic() string {
	return `package controller

// Reconcile is called when a ConfigVault CR changes.
// 1. Fetch the ConfigVault CR
// 2. Call ConfigVault API to create/update the config
// 3. Update the CR status with version and sync time
//
// The operator watches for ConfigVault CRs across all namespaces
// and pushes changes to the ConfigVault server via its API.
//
// Mount injection: A mutating webhook watches for pods with
// annotations like configvault.io/inject: "true" and injects
// an init container that fetches configs from the server.
`
}

// TerraformExamples returns example Terraform configurations.
func TerraformExamples() string {
	return `terraform {
  required_providers {
    configvault = {
      source  = "itsPremkumar/configvault"
      version = "~> 1.0.0"
    }
  }
}

provider "configvault" {
  endpoint = "http://configvault.internal:8080"
  token    = var.configvault_token
}

# Plain config
resource "configvault_config" "db_host" {
  path  = "production:database_host"
  value = "prod-db.internal:5432"
}

# Secret config (encrypted)
resource "configvault_secret" "api_key" {
  path  = "myapp:api_key"
  value = "sk-live-key-abc123"
}

# Hierarchical configs
resource "configvault_config" "replicas" {
  path  = "production:myapp:replica_count"
  value = "5"
}

# Read config from ConfigVault
data "configvault_secret" "api_key" {
  path    = "myapp:api_key"
  decrypt = true
}

output "api_key" {
  value     = data.configvault_secret.api_key.value
  sensitive = true
}
`
}

// Annotations returns the list of Kubernetes pod annotations for injection.
func Annotations() map[string]string {
	return map[string]string{
		"configvault.io/inject":            "true",
		"configvault.io/prefix":            "myapp:",
		"configvault.io/mount-path":        "/etc/configvault",
		"configvault.io/region":            "us-east",
		"configvault.io/auto-reload":       "true",
	}
}

// ValidateAnnotations checks if required annotations are present.
func ValidateAnnotations(annotations map[string]string) error {
	if v, ok := annotations["configvault.io/inject"]; !ok || v != "true" {
		return fmt.Errorf("configvault.io/inject annotation is required")
	}
	if _, ok := annotations["configvault.io/prefix"]; !ok {
		return fmt.Errorf("configvault.io/prefix annotation is required")
	}
	return nil
}

// GenerateEncryptionKey generates a new hex-encoded 32-byte key for K8s secret.
func GenerateEncryptionKey() string {
	// This is a placeholder - in production use crypto/rand
	return "placeholder-replace-with-crypto-random-hex-key"
}

// WebhookConfig returns the mutating webhook configuration.
func WebhookConfig() string {
	return `apiVersion: admissionregistration.k8s.io/v1
kind: MutatingWebhookConfiguration
metadata:
  name: configvault-injector
webhooks:
  - name: inject.configvault.io
    clientConfig:
      service:
        name: configvault-operator
        namespace: configvault
        path: "/inject"
      caBundle: ${CA_BUNDLE}
    rules:
      - operations: ["CREATE", "UPDATE"]
        apiGroups: [""]
        apiVersions: ["v1"]
        resources: ["pods"]
    admissionReviewVersions: ["v1"]
    sideEffects: None
    timeoutSeconds: 10
`
}
